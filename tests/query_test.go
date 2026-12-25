package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	databasetypes "github.com/gradii/framework/database/types"

	"github.com/google/uuid"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/mysql"
	"github.com/gradii/postgres"
	"github.com/gradii/sqlite"
	"github.com/gradii/sqlserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
)

type QueryTestSuite struct {
	suite.Suite
	queries         map[string]*TestQuery
	additionalQuery *TestQuery
}

func TestQueryTestSuite(t *testing.T) {
	t.Parallel()
	suite.Run(t, &QueryTestSuite{
		queries: make(map[string]*TestQuery),
	})
}

func (s *QueryTestSuite) SetupSuite() {
	s.queries = NewTestQueryBuilder().All("", false)
	s.additionalQuery = NewTestQueryBuilder().Postgres("", false)
}

func (s *QueryTestSuite) SetupTest() {
	for _, query := range s.queries {
		query.CreateTable()
	}
	s.additionalQuery.CreateTable()
}

func (s *QueryTestSuite) TearDownSuite() {
	if s.queries[sqlite.Name] != nil {
		docker, err := s.queries[sqlite.Name].Driver().Docker()
		s.NoError(err)
		s.NoError(docker.Shutdown())
	}
}

func (s *QueryTestSuite) TestAssociation() {
	for driver, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "Find",
				setup: func() {
					user := User{
						Name: "association_find_name",
						age:  1,
					}

					s.Nil(query.Query[User]().Create(&user))
					addr := &Address{Name: "association_find_address"}
					s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
					user.Address = addr
					s.True(user.ID > 0)
					s.True(user.Address.ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)

					userAddress, err := query.Tx().HasOne[Address](user1, "Address").First()
					s.Nil(err)
					s.Require().NotNil(userAddress)
					s.True(userAddress.ID > 0)
					s.Equal("association_find_address", userAddress.Name)
				},
			},
			{
				name: "hasOne Append",
				setup: func() {
					user := User{
						Name: "association_has_one_append_name",
					}

					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					addr := &Address{Name: "association_has_one_append_address"}
					s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
					user.Address = addr
					s.True(user.Address.ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err, driver)
					s.Require().NotNil(user1, driver)
					s.True(user1.ID > 0, driver)
					// Replace existing hasOne: delete old then save new.
					_, err = query.Tx().HasOne[Address](user1, "Address").Delete()
					s.Nil(err, driver)
					s.Nil(query.Tx().HasOne[Address](user1, "Address").Save(&Address{Name: "association_has_one_append_address1"}), driver)

					s.Nil(query.Query[User]().Load(user1, "Address"), driver)
					s.True(user1.Address.ID > 0, driver)
					s.Equal("association_has_one_append_address1", user1.Address.Name, driver)
				},
			},
			{
				name: "hasMany Append",
				setup: func() {
					user := User{
						Name: "association_has_many_append_name",
					}

					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					books := []Book{
						{Name: "association_has_many_append_address1"},
						{Name: "association_has_many_append_address2"},
					}
					s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
					user.Books = []*Book{&books[0], &books[1]}
					s.True(user.Books[0].ID > 0)
					s.True(user.Books[1].ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Nil(query.Tx().HasMany[Book](user1, "Books").Save(&Book{Name: "association_has_many_append_address3"}))

					s.Nil(query.Query[User]().Load(user1, "Books", contractsorm.Rel[Book](func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
						return q.OrderBy("id")
					})))
					s.Require().Equal(3, len(user1.Books))
					s.Equal("association_has_many_append_address3", user1.Books[2].Name)
				},
			},
			{
				name: "hasOne Replace",
				setup: func() {
					user := User{
						Name: "association_has_one_append_name",
					}

					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					addr := &Address{Name: "association_has_one_append_address"}
					s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
					user.Address = addr
					s.True(user.Address.ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					// New design: explicit two-step for HasOne replace.
					_, err = query.Tx().HasOne[Address](user1, "Address").Delete()
					s.Nil(err)
					s.Nil(query.Tx().HasOne[Address](user1, "Address").Save(&Address{Name: "association_has_one_append_address1"}))

					s.Nil(query.Query[User]().Load(user1, "Address"))
					s.True(user1.Address.ID > 0)
					s.Equal("association_has_one_append_address1", user1.Address.Name)
				},
			},
			{
				name: "hasMany Replace",
				setup: func() {
					user := User{
						Name: "association_has_many_replace_name",
					}

					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					books := []Book{
						{Name: "association_has_many_replace_address1"},
						{Name: "association_has_many_replace_address2"},
					}
					s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
					user.Books = []*Book{&books[0], &books[1]}
					s.True(user.Books[0].ID > 0)
					s.True(user.Books[1].ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					// New design: explicit two-step for HasMany replace (old .Replace would fail on NOT NULL FK)
					_, err = query.Tx().HasMany[Book](user1, "Books").Delete()
					s.Nil(err)
					s.Nil(query.Tx().HasMany[Book](user1, "Books").Save(&Book{Name: "association_has_many_replace_address3"}))

					s.Nil(query.Query[User]().Load(user1, "Books"))
					s.Require().Equal(1, len(user1.Books))
					s.Equal("association_has_many_replace_address3", user1.Books[0].Name)
				},
			},
			{
				name: "Delete",
				setup: func() {
					user := User{
						Name: "association_delete_name",
					}

					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					addr := &Address{Name: "association_delete_address"}
					s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
					user.Address = addr
					s.True(user.Address.ID > 0)

					// No ID when Delete — new design: true delete (not nullify FK)
					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					_, err = query.Tx().HasOne[Address](user1, "Address").Where("name", "association_delete_address").Delete()
					s.Nil(err)

					s.Nil(query.Query[User]().Load(user1, "Address"))
					s.Nil(user1.Address)

					// Has ID when Delete
					user2, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user2)
					s.True(user2.ID > 0)
					_, err = query.Tx().HasOne[Address](user2, "Address").Where("id", addr.ID).Delete()
					s.Nil(err)

					s.Nil(query.Query[User]().Load(user2, "Address"))
					s.Nil(user2.Address)
				},
			},
			{
				name: "Clear",
				setup: func() {
					user := User{
						Name: "association_clear_name",
					}

					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					addr := &Address{Name: "association_clear_address"}
					s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
					user.Address = addr
					s.True(user.Address.ID > 0)

					// No ID when Delete
					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					_, err = query.Tx().HasOne[Address](user1, "Address").Delete()
					s.Nil(err)

					s.Nil(query.Query[User]().Load(user1, "Address"))
					s.Nil(user1.Address)
				},
			},
			{
				name: "Count",
				setup: func() {
					user := User{
						Name: "association_count_name",
					}

					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					books := []Book{
						{Name: "association_count_address1"},
						{Name: "association_count_address2"},
					}
					s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
					user.Books = []*Book{&books[0], &books[1]}
					s.True(user.Books[0].ID > 0)
					s.True(user.Books[1].ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					count, err := query.Tx().HasMany[Book](user1, "Books").Count()
					s.Nil(err)
					s.Equal(int64(2), count)
				},
			},
		}

		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestBelongsTo() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := &User{
				Name: "belongs_to_name",
			}

			s.Nil(query.Query[User]().Create(user))
			s.True(user.ID > 0)
			addr := &Address{Name: "belongs_to_address"}
			s.Nil(query.Tx().HasOne[Address](user, "Address").Save(addr))
			user.Address = addr
			s.True(user.Address.ID > 0)

			userAddress, err := query.Query[Address]().With("User").Where("name", "belongs_to_address").First()
			s.Nil(err)
			s.Require().NotNil(userAddress)
			s.True(userAddress.ID > 0)
			s.True(userAddress.User.ID > 0)
		})
	}
}

func (s *QueryTestSuite) TestCount() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "count_user", Avatar: "count_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "count_user", Avatar: "count_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			count, err := query.Query[User]().Where("name", "count_user").Count()
			s.Nil(err)
			s.Equal(int64(2), count)

			count, err = query.EngineQuery().Table("users").Where("avatar", "count_avatar1").Count()
			s.Nil(err)
			s.Equal(int64(1), count)

			count, err = query.Query[User]().Select("name", "avatar").Where("avatar", "count_avatar1").Count()
			s.Nil(err)
			s.Equal(int64(1), count)

			count, err = query.Query[User]().Select("name as n", "avatar").Where("avatar", "count_avatar1").Count()
			s.Nil(err)
			s.Equal(int64(1), count)

			count, err = query.Query[User]().Select("name as n").Where("avatar", "count_avatar1").Count()
			s.Nil(err)
			s.Equal(int64(1), count)

			count, err = query.Query[User]().Select("name as n").Where("avatar", "count_avatar1").Count()
			s.Nil(err)
			s.Equal(int64(1), count)

			count, err = query.Query[User]().Select("name").Where("avatar", "count_avatar1").Count()
			s.Nil(err)
			s.Equal(int64(1), count)
		})
	}
}

func (s *QueryTestSuite) TestCreate() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "success by struct",
				setup: func() {
					user := User{Name: "create_user"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
				},
			},
			{
				name: "batch create success by struct",
				setup: func() {
					users := []User{
						{Name: "batch_create_user_by_struct_1"},
						{Name: "batch_create_user_by_struct_2"},
					}
					s.Nil(query.Query[User]().CreateMany(users))
					s.True(users[0].ID > 0)
					s.True(users[1].ID > 0)
				},
			},
			{
				name: "success by map",
				setup: func() {
					s.Nil(query.EngineQuery().Table("users").Create(map[string]any{
						"name":       "create_by_map_name1",
						"avatar":     "create_by_map_avatar1",
						"created_at": carbon.Now(),
						"updated_at": carbon.Now(),
					}))

					user1, err := query.Query[User]().Where("name", "create_by_map_name1").
						Where("avatar", "create_by_map_avatar1").First()
					s.NoError(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)

					s.Nil(query.EngineQuery().Model(User{}).Create(map[string]any{
						"Name":      "create_by_map_name2",
						"Avatar":    "create_by_map_avatar2",
						"CreatedAt": carbon.Now(),
						"UpdatedAt": carbon.Now(),
					}))

					user2, err := query.Query[User]().Where("name", "create_by_map_name2").
						Where("avatar", "create_by_map_avatar2").First()
					s.NoError(err)
					s.Require().NotNil(user2)
					s.True(user2.ID > 0)
				},
			},
			{
				name: "batch create success by map",
				setup: func() {
					s.Nil(query.EngineQuery().Table("users").Create([]map[string]any{
						{
							"name":       "batch_create_by_map_name1",
							"avatar":     "batch_create_by_map_avatar1",
							"created_at": carbon.Now(),
							"updated_at": carbon.Now(),
						},
						{
							"name":       "batch_create_by_map_name2",
							"avatar":     "batch_create_by_map_avatar2",
							"created_at": carbon.Now(),
							"updated_at": carbon.Now(),
						},
					}))

					users1, err := query.Query[User]().Where("name", "batch_create_by_map_name1").OrWhere("name", "batch_create_by_map_name2").Get()
					s.NoError(err)
					s.Len(users1, 2)

					// The []map should be a pointer, otherwise gorm will throw an error
					s.Nil(query.EngineQuery().Model(User{}).Create(&[]map[string]any{
						{
							"Name":      "batch_create_by_map_name3",
							"Avatar":    "batch_create_by_map_avatar3",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
						{
							"Name":      "batch_create_by_map_name4",
							"Avatar":    "batch_create_by_map_avatar4",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
					}))

					users2, err := query.Query[User]().Where("name", "batch_create_by_map_name3").OrWhere("name", "batch_create_by_map_name4").Get()
					s.NoError(err)
					s.Len(users2, 2)
				},
			},
			{
				name: "success when refresh connection",
				setup: func() {
					config := s.additionalQuery.Driver().Pool().Writers[0]
					config.Connection = "dummy"
					mockDatabaseConfig(query.MockConfig(), config)

					people := People{Body: "create_people"}
					s.Nil(query.Query[People]().Create(&people))
					s.True(people.ID > 0)

					count, err := query.EngineQuery().Table("peoples").Where("body", "create_people").Count()
					s.NoError(err)
					s.True(count == 0)

					s.Nil(query.EngineQuery().Model(&People{}).Create(map[string]any{
						"body":       "create_people1",
						"created_at": carbon.Now(),
						"updated_at": carbon.Now(),
					}))

					people1, err := query.Query[People]().Where("body", "create_people1").First()
					s.Nil(err)
					s.Require().NotNil(people1)
					s.True(people1.ID > 0)

					count, err = query.EngineQuery().Table("peoples").Where("body", "create_people1").Count()
					s.NoError(err)
					s.True(count == 0)
				},
			},
			{
				name: "success when create with no relationships",
				setup: func() {
					user := User{Name: "create_user", Address: &Address{}, Books: []*Book{{}, {}}}
					user.Address.Name = "create_address"
					user.Books[0].Name = "create_book0"
					user.Books[1].Name = "create_book1"
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.True(user.Address.ID == 0)
					s.True(user.Books[0].ID == 0)
					s.True(user.Books[1].ID == 0)
				},
			},
			{
				name: "success when create with select Associations",
				setup: func() {
					user := User{Name: "create_user"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					addr := &Address{Name: "create_address"}
					s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
					user.Address = addr
					books := []Book{{Name: "create_book0"}, {Name: "create_book1"}}
					s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
					user.Books = []*Book{&books[0], &books[1]}
					s.True(user.Address.ID > 0)
					s.True(user.Books[0].ID > 0)
					s.True(user.Books[1].ID > 0)
				},
			},
			{
				name: "success when create with select fields",
				setup: func() {
					// Relations are no longer auto-created by Select; set them to nil
					// to verify the field selection works on the parent only.
					user := User{Name: "create_user", Avatar: "create_avatar"}
					s.Nil(query.Query[User]().Select("Name", "Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Nil(user.Address)
					s.Nil(user.Books)
				},
			},
			{
				name: "success when create with omit fields",
				setup: func() {
					// Relations are no longer auto-created/omitted by Omit; set them to nil
					// to verify the field selection works on the parent only.
					user := User{Name: "create_user", Avatar: "create_avatar"}
					s.Nil(query.Query[User]().Omit("Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Nil(user.Address)
					s.Nil(user.Books)

					// Avatar should not be persisted because it was omitted
					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Empty(user1.Avatar)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestCursor() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "cursor_user", Avatar: "cursor_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)
			addr := &Address{Name: "cursor_address"}
			s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
			user.Address = addr
			books := []Book{{Name: "cursor_book"}}
			s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
			user.Books = []*Book{&books[0]}

			user1 := User{Name: "cursor_user", Avatar: "cursor_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "cursor_user", Avatar: "cursor_avatar2"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)
			res, err := query.Query[User]().Delete(&user2)
			s.Nil(err)
			s.Equal(int64(1), res.RowsAffected)

			// success
			users := query.Query[User]().Where("name", "cursor_user").WithTrashed().With("Address").With("Books").Cursor()
			var size int
			var addressNum int
			var bookNum int
			for row := range users {
				s.Nil(row.Err())
				var tempUser User
				s.Nil(row.Scan(&tempUser))
				s.True(tempUser.ID > 0)
				s.True(len(tempUser.Name) > 0)
				s.NotEmpty(tempUser.CreatedAt.String())
				s.NotEmpty(tempUser.UpdatedAt.String())
				s.Equal(tempUser.DeletedAt.Valid, tempUser.ID == user2.ID)
				size++

				if tempUser.Address != nil {
					addressNum++
				}
				bookNum += len(tempUser.Books)
			}
			s.Equal(3, size)
			s.Equal(1, addressNum)
			s.Equal(1, bookNum)

			// error
			for row := range query.EngineQuery().Table("not_exist").Cursor() {
				err1 := row.Err()
				s.Error(err1)

				err2 := row.Scan(map[string]any{})
				s.Error(err2)

				s.Equal(err1, err2)
			}
		})
	}
}

func (s *QueryTestSuite) TestCursor_WithJson_ScanMap() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			data := []JsonData{
				{
					Data: `{"string":"first","int":1,"float":123.456,"bool":true,"array":["abc","def","ghi"],"nested":{"string":"first","int":456},"objects":[{"level":"first","value":"abc"},{"level":"second","value":"def"}]}`,
				},
				{
					Data: `{"string":"second","int":2,"float":789.123,"bool":false,"array":["jkl","def","abc"]}`,
				},
			}
			s.Nil(query.Query[JsonData]().CreateMany(data))

			type Result struct {
				Data map[string]any
			}

			var result []Result
			jsonData := query.Query[JsonData]().Cursor()
			for row := range jsonData {
				var res Result
				s.NoError(row.Scan(&res))
				result = append(result, res)
			}

			s.Equal(2, len(result))
			s.Equal(map[string]any{
				"string": "first",
				"int":    float64(1),
				"float":  123.456,
				"bool":   true,
				"array":  []any{"abc", "def", "ghi"},
				"nested": map[string]any{
					"string": "first",
					"int":    float64(456),
				},
				"objects": []any{
					map[string]any{
						"level": "first",
						"value": "abc",
					},
					map[string]any{
						"level": "second",
						"value": "def",
					},
				},
			}, result[0].Data)
			s.Equal(map[string]any{
				"string": "second",
				"int":    float64(2),
				"float":  789.123,
				"bool":   false,
				"array":  []any{"jkl", "def", "abc"},
			}, result[1].Data)
		})
	}
}

func (s *QueryTestSuite) TestCursor_WithJson_ScanStringSlice() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			data := []JsonData{
				{
					Data: `["a","b","c"]`,
				},
				{
					Data: `["d","e","f"]`,
				},
			}
			s.Nil(query.Query[JsonData]().CreateMany(data))

			type Result struct {
				Data []string
			}

			var result []Result
			jsonData := query.Query[JsonData]().Cursor()
			for row := range jsonData {
				var res Result
				s.NoError(row.Scan(&res))
				result = append(result, res)
			}

			s.Require().Equal(2, len(result))
			s.Equal([]string{"a", "b", "c"}, result[0].Data)
			s.Equal([]string{"d", "e", "f"}, result[1].Data)
		})
	}
}

func (s *QueryTestSuite) TestCursor_WithJson_ScanIntSlice() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			data := []JsonData{
				{
					Data: `[1,2,3]`,
				},
				{
					Data: `[4,5,6]`,
				},
			}
			s.Nil(query.Query[JsonData]().CreateMany(data))

			type Result struct {
				Data []int
			}

			var result []Result
			jsonData := query.Query[JsonData]().Cursor()
			for row := range jsonData {
				var res Result
				s.NoError(row.Scan(&res))
				result = append(result, res)
			}

			s.Require().Equal(2, len(result))
			s.Equal([]int{1, 2, 3}, result[0].Data)
			s.Equal([]int{4, 5, 6}, result[1].Data)
		})
	}
}

type ResultData struct {
	String string
	Int    int
	Float  float64
	Bool   bool
	Array  []string
	Nested struct {
		String string
		Int    int
	}
	Objects []struct {
		Level string
		Value string
	}
}

func (r *ResultData) Scan(value any) error {
	var document databasetypes.JSON
	if err := document.Scan(value); err != nil {
		return err
	}
	var decoded ResultData
	if document != nil {
		if err := json.Unmarshal(document, &decoded); err != nil {
			return err
		}
	}
	*r = decoded
	return nil
}

func (s *QueryTestSuite) TestCursor_WithJson_ScanStruct() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			data := []JsonData{
				{
					Data: `{"string":"first","int":1,"float":123.456,"bool":true,"array":["abc","def","ghi"],"nested":{"string":"first","int":456},"objects":[{"level":"first","value":"abc"},{"level":"second","value":"def"}]}`,
				},
				{
					Data: `{"string":"second","int":2,"float":789.123,"bool":false,"array":["jkl","def","abc"]}`,
				},
			}
			s.Nil(query.Query[JsonData]().CreateMany(data))

			type Result struct {
				Data ResultData
			}

			var result []Result
			jsonData := query.Query[JsonData]().Cursor()
			for row := range jsonData {
				var res Result
				s.NoError(row.Scan(&res))
				result = append(result, res)
			}

			s.Equal(2, len(result))
			s.Equal(ResultData{
				String: "first",
				Int:    1,
				Float:  123.456,
				Bool:   true,
				Array:  []string{"abc", "def", "ghi"},
				Nested: struct {
					String string
					Int    int
				}{
					String: "first",
					Int:    456,
				},
				Objects: []struct {
					Level string
					Value string
				}{
					{
						Level: "first",
						Value: "abc",
					},
					{
						Level: "second",
						Value: "def",
					},
				},
			}, result[0].Data)
			s.Equal(ResultData{
				String: "second",
				Int:    2,
				Float:  789.123,
				Bool:   false,
				Array:  []string{"jkl", "def", "abc"},
			}, result[1].Data)
		})
	}
}

func (s *QueryTestSuite) TestDBRaw() {
	userName := "db_raw"
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: userName}

			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)
			switch driver {
			case sqlserver.Name, mysql.Name:
				res, err := query.Query[User]().Model(&user).Update("Name", databasedb.Raw("concat(name, ?)", driver))
				s.Nil(err)
				s.Equal(int64(1), res.RowsAffected)
			default:
				res, err := query.Query[User]().Model(&user).Update("Name", databasedb.Raw("name || ?", driver))
				s.Nil(err)
				s.Equal(int64(1), res.RowsAffected)
			}

			user1, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user1.ID > 0)
			s.True(user1.Name == userName+driver)
		})
	}
}

func (s *QueryTestSuite) TestDelete() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "success",
				setup: func() {
					user := User{Name: "delete_user", Avatar: "delete_avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					res, err := query.Query[User]().Delete(&user)
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Nil(user1)
				},
			},
			{
				name: "success by table",
				setup: func() {
					user := User{Name: "delete_user_by_table", Avatar: "delete_avatar_by_table"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					res, err := query.EngineQuery().Table("users").Where("name", "delete_user_by_table").Delete()
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Nil(user1)
				},
			},
			{
				name: "success by model",
				setup: func() {
					user := User{Name: "delete_user_by_model", Avatar: "delete_avatar_by_model"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					res, err := query.Query[User]().Where("name", "delete_user_by_model").Delete()
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Nil(user1)
				},
			},
			{
				name: "success when refresh connection",
				setup: func() {
					user := User{Name: "delete_user", Avatar: "delete_avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					res, err := query.Query[User]().Delete(&user)
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Nil(user1)

					// refresh connection
					config := s.additionalQuery.Driver().Pool().Writers[0]
					config.Connection = "dummy"
					mockDatabaseConfig(query.MockConfig(), config)

					people := People{Body: "delete_people"}
					s.Nil(query.Query[People]().Create(&people))
					s.True(people.ID > 0)

					res, err = query.Query[People]().Delete(&people)
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)

					people1, err := query.Query[People]().Find(people.ID)
					s.Nil(err)
					s.Nil(people1)
				},
			},
			{
				name: "success by id",
				setup: func() {
					user := User{Name: "delete_user", Avatar: "delete_avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					res, err := query.Query[User]().Where("id", user.ID).Delete(&User{})
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Nil(user1)
				},
			},
			{
				name: "success by multiple",
				setup: func() {
					users := []User{{Name: "delete_user", Avatar: "delete_avatar"}, {Name: "delete_user1", Avatar: "delete_avatar1"}}
					s.Nil(query.Query[User]().CreateMany(users))
					s.True(users[0].ID > 0)
					s.True(users[1].ID > 0)

					res, err := query.Query[User]().WhereIn("id", []any{users[0].ID, users[1].ID}).Delete(&User{})
					s.Nil(err)
					s.Equal(int64(2), res.RowsAffected)

					// A bare OrWhere would render "name = ? or name = ? and deleted_at is null", where AND
					// binds tighter than OR and the soft-deleted first row still matches. Group the names so
					// the scope applies to both, as Laravel's whereIn does.
					count, err := query.Query[User]().WhereIn("name", []any{"delete_user", "delete_user1"}).Count()
					s.Nil(err)
					s.Equal(int64(0), count)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestDistinct() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "distinct_user", Avatar: "distinct_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "distinct_user", Avatar: "distinct_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "distinct_user", Avatar: "distinct_avatar"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			users, err := query.Query[User]().Distinct().Get()
			s.Nil(err)
			s.Equal(3, len(users))

			users, err = query.Query[User]().Distinct("name").FindMany([]any{user.ID, user1.ID})
			s.Nil(err)
			if driver == postgres.Name {
				s.Require().Len(users, 1)
			} else {
				s.Require().Len(users, 2)
			}
			s.NotZero(users[0].ID)
			s.NotEmpty(users[0].Avatar)

			users, err = query.Query[User]().Distinct("name", "avatar").FindMany([]any{user.ID, user1.ID})
			s.Nil(err)
			s.Equal(2, len(users))

			users, err = query.Query[User]().Distinct().Select("name").FindMany([]any{user.ID, user1.ID})
			s.Nil(err)
			s.Equal(1, len(users))

			// A bare Distinct().Count() aggregates over all columns, so the
			// grammar renders count(*) (Laravel's Grammar::compileAggregate
			// only prepends distinct when the column is not '*').
			count, err := query.Query[User]().Distinct().Count()
			s.NoError(err)
			s.Equal(int64(3), count)

			count, err = query.Query[User]().Distinct("avatar").Select("name").Count()
			s.NoError(err)
			s.Equal(int64(2), count)

			count, err = query.Query[User]().Distinct("name").Count()
			s.Nil(err)
			s.Equal(int64(1), count)

			count, err = query.Query[User]().Distinct("name").Select("name").Count()
			s.Nil(err)
			s.Equal(int64(1), count)

			// Laravel emits count(distinct name, avatar); only MySQL accepts multiple arguments here.
			count, err = query.Query[User]().Distinct("name", "avatar").Count()
			if driver == mysql.Name {
				s.NoError(err)
				s.Equal(int64(2), count)
			} else {
				s.Error(err)
			}
		})
	}
}

func (s *QueryTestSuite) TestEvent_Creating() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "trigger when create by struct",
				setup: func() {
					user := User{Name: "event_creating_name"}
					s.Nil(query.Query[User]().Create(&user))
					s.Equal("event_creating_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_creating_name", user1.Name)
					s.Equal("event_creating_avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when create by map",
				setup: func() {
					s.Nil(query.EngineQuery().Model(&User{}).Create(map[string]any{
						"name":       "event_creating_by_map_name",
						"avatar":     "event_creating_by_map_avatar",
						"created_at": carbon.Now(),
						"updated_at": carbon.Now(),
					}))

					user, err := query.Query[User]().Where("name", "event_creating_by_map_name").Find()
					s.Nil(err)
					s.Require().NotNil(user)
					s.Equal("event_creating_by_map_avatar1", user.Avatar)
				},
			},
			{
				name: "trigger when FirstOrCreate",
				setup: func() {
					user, err := query.Query[User]().FirstOrCreate(User{Name: "event_creating_FirstOrCreate_name"})
					s.Nil(err)
					s.Require().NotNil(user)
					s.True(user.ID > 0)
					s.Equal("event_creating_FirstOrCreate_name", user.Name)
					s.Equal("event_creating_FirstOrCreate_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_creating_FirstOrCreate_name", user1.Name)
					s.Equal("event_creating_FirstOrCreate_avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when create with omit",
				setup: func() {
					user := User{Name: "event_creating_omit_create_name", Avatar: "ignored"}
					s.Nil(query.Query[User]().Omit("Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Equal("event_creating_omit_create_avatar", user.Avatar)
				},
			},
			{
				name: "trigger when create with select",
				setup: func() {
					user := User{Name: "event_creating_select_create_name"}
					s.Nil(query.Query[User]().Select("Name", "Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Equal("event_creating_select_create_avatar", user.Avatar)
				},
			},
			{
				name: "trigger when save",
				setup: func() {
					user := User{Name: "event_creating_save_name"}
					s.Nil(query.Query[User]().Save(&user))
					s.True(user.ID > 0)
					s.Equal("event_creating_save_avatar", user.Avatar)
				},
			},
			{
				name: "not trigger when creating by slice struct",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "creating event with slice struct")
					users := []User{{Name: "event_creating_slice_name"}, {Name: "event_creating_slice_name1"}}
					s.Nil(query.Query[User]().WithContext(ctx).CreateMany(users))
				},
			},
			{
				name: "not trigger when creating by slice map",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "creating event with slice map")
					users := []map[string]any{
						{
							"Name":      "event_creating_slice_name",
							"Avatar":    "event_creating_slice_avatar",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
						{
							"Name":      "event_creating_slice_name1",
							"Avatar":    "event_creating_slice_avatar1",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
					}
					s.Nil(query.Tx().WithContext(ctx).EngineQuery().Model(&User{}).Create(&users))
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestEvent_Created() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "trigger when create by struct",
				setup: func() {
					user := User{Name: "event_created_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.Equal(fmt.Sprintf("event_created_avatar_%d", user.ID), user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_created_name", user1.Name)
					s.Equal("avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when create by map",
				setup: func() {
					userMap := map[string]any{
						"name":       "event_created_by_map_name",
						"avatar":     "event_created_by_map_avatar",
						"created_at": carbon.Now(),
						"updated_at": carbon.Now(),
					}
					s.Nil(query.EngineQuery().Model(&User{}).Create(userMap))

					s.Equal("event_created_by_map_avatar1", userMap["avatar"])

					user, err := query.Query[User]().Where("name", "event_created_by_map_name").Find()
					s.Nil(err)
					s.Require().NotNil(user)
					s.Equal("event_created_by_map_avatar", user.Avatar)
				},
			},
			{
				name: "trigger when FirstOrCreate",
				setup: func() {
					user, err := query.Query[User]().FirstOrCreate(User{Name: "event_created_FirstOrCreate_name"})
					s.Nil(err)
					s.Require().NotNil(user)
					s.True(user.ID > 0)
					s.Equal("event_created_FirstOrCreate_name", user.Name)
					s.Equal(fmt.Sprintf("event_created_FirstOrCreate_avatar_%d", user.ID), user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_created_FirstOrCreate_name", user1.Name)
					s.Empty(user1.Avatar)
				},
			},
			{
				name: "trigger when create with omit",
				setup: func() {
					user := User{Name: "event_created_omit_create_name", Avatar: "ignored"}
					s.Nil(query.Query[User]().Omit("Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Equal(fmt.Sprintf("event_created_omit_create_avatar_%d", user.ID), user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_created_omit_create_name", user1.Name)
					s.Empty(user1.Avatar)
				},
			},
			{
				name: "trigger when create with select",
				setup: func() {
					user := User{Name: "event_created_select_create_name"}
					s.Nil(query.Query[User]().Select("ID", "Name", "Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Equal(fmt.Sprintf("event_created_select_create_avatar_%d", user.ID), user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_created_select_create_name", user1.Name)
					s.Empty(user1.Avatar)
				},
			},
			{
				name: "trigger when save",
				setup: func() {
					user := User{Name: "event_created_save_name"}
					s.Nil(query.Query[User]().Save(&user))
					s.True(user.ID > 0)
					s.Equal(fmt.Sprintf("event_created_save_avatar_%d", user.ID), user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_created_save_name", user1.Name)
					s.Empty(user1.Avatar)
				},
			},
			{
				name: "not trigger when creating by slice struct",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "created event with slice struct")
					users := []User{{Name: "event_created_slice_name"}, {Name: "event_created_slice_name1"}}
					s.Nil(query.Query[User]().WithContext(ctx).CreateMany(users))
				},
			},
			{
				name: "not trigger when creating by slice map",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "created event with slice map")
					users := []map[string]any{
						{
							"Name":      "event_created_slice_name",
							"Avatar":    "event_created_slice_avatar",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
						{
							"Name":      "event_created_slice_name1",
							"Avatar":    "event_created_slice_avatar1",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
					}
					s.Nil(query.Tx().WithContext(ctx).EngineQuery().Model(&User{}).Create(&users))
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestEvent_Saving() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "trigger when create by struct",
				setup: func() {
					user := User{Name: "event_saving_create_name"}
					s.Nil(query.Query[User]().Create(&user))
					s.Equal("event_saving_create_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saving_create_name", user1.Name)
					s.Equal("event_saving_create_avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when create by map",
				setup: func() {
					userMap := map[string]any{
						"name":       "event_saving_create_by_map_name",
						"avatar":     "event_saving_create_by_map_avatar",
						"created_at": carbon.Now(),
						"updated_at": carbon.Now(),
					}
					s.Nil(query.EngineQuery().Model(&User{}).Create(userMap))
					s.Equal("event_saving_create_by_map_avatar1", userMap["avatar"])

					user1, err := query.Query[User]().Where("name", "event_saving_create_by_map_name").Find()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saving_create_by_map_avatar1", user1.Avatar)
				},
			},
			{
				name: "trigger when create with omit",
				setup: func() {
					user := User{Name: "event_saving_omit_create_name", Avatar: "ignored"}
					s.Nil(query.Query[User]().Omit("Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Equal("event_saving_omit_create_avatar", user.Avatar)
				},
			},
			{
				name: "trigger when create with select",
				setup: func() {
					user := User{Name: "event_saving_select_create_name"}
					s.Nil(query.Query[User]().Select("Name", "Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Equal("event_saving_select_create_avatar", user.Avatar)
				},
			},
			{
				name: "trigger when FirstOrCreate",
				setup: func() {
					user, err := query.Query[User]().FirstOrCreate(User{Name: "event_saving_FirstOrCreate_name"})
					s.Nil(err)
					s.Require().NotNil(user)
					s.True(user.ID > 0)
					s.Equal("event_saving_FirstOrCreate_name", user.Name)
					s.Equal("event_saving_FirstOrCreate_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saving_FirstOrCreate_name", user1.Name)
					s.Equal("event_saving_FirstOrCreate_avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when save",
				setup: func() {
					user := User{Name: "event_saving_save_name"}
					s.Nil(query.Query[User]().Save(&user))
					s.True(user.ID > 0)
					s.Equal("event_saving_save_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saving_save_name", user1.Name)
					s.Equal("event_saving_save_avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when update by single column",
				setup: func() {
					user := User{Name: "event_saving_single_update_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Create(&user))

					res, err := query.Query[User]().Model(&user).Update("avatar", "event_saving_single_update_avatar")
					s.Nil(err)
					s.Equal(int64(1), res.RowsAffected)
					s.Equal("event_saving_single_update_avatar1", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saving_single_update_name", user1.Name)
					s.Equal("event_saving_single_update_avatar1", user1.Avatar)
				},
			},
			{
				name: "not trigger when creating by slice struct",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "saving event with slice struct")
					users := []User{{Name: "event_saving_slice_name"}, {Name: "event_saving_slice_name1"}}
					s.Nil(query.Query[User]().WithContext(ctx).CreateMany(users))
				},
			},
			{
				name: "not trigger when creating by slice map",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "saving event with slice map")
					users := []map[string]any{
						{
							"Name":      "event_creating_slice_name",
							"Avatar":    "event_creating_slice_avatar",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
						{
							"Name":      "event_creating_slice_name1",
							"Avatar":    "event_creating_slice_avatar1",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
					}
					s.Nil(query.Tx().WithContext(ctx).EngineQuery().Model(&User{}).Create(&users))
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestEvent_Saved() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "trigger when create",
				setup: func() {
					user := User{Name: "event_saved_create_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.Equal("event_saved_create_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saved_create_name", user1.Name)
					s.Equal("avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when create by map",
				setup: func() {
					userMap := map[string]any{
						"name":       "event_saved_create_by_map_name",
						"avatar":     "event_saved_create_by_map_avatar",
						"created_at": carbon.Now(),
						"updated_at": carbon.Now(),
					}
					s.Nil(query.EngineQuery().Model(&User{}).Create(userMap))
					s.Equal("event_saved_create_by_map_avatar1", userMap["avatar"])

					user1, err := query.Query[User]().Where("name", "event_saved_create_by_map_name").Find()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saved_create_by_map_avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when create with omit",
				setup: func() {
					user := User{Name: "event_saved_omit_create_name", Avatar: "ignored"}
					s.Nil(query.Query[User]().Omit("Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Equal("event_saved_omit_create_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Empty(user1.Avatar)
				},
			},
			{
				name: "trigger when create with select",
				setup: func() {
					user := User{Name: "event_saved_select_create_name"}
					s.Nil(query.Query[User]().Select("Name", "Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Equal("event_saved_select_create_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Empty(user1.Avatar)
				},
			},
			{
				name: "trigger when FirstOrCreate",
				setup: func() {
					user, err := query.Query[User]().FirstOrCreate(User{Name: "event_saved_FirstOrCreate_name"})
					s.Nil(err)
					s.Require().NotNil(user)
					s.True(user.ID > 0)
					s.Equal("event_saved_FirstOrCreate_name", user.Name)
					s.Equal("event_saved_FirstOrCreate_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saved_FirstOrCreate_name", user1.Name)
					s.Empty(user1.Avatar)
				},
			},
			{
				name: "trigger when save",
				setup: func() {
					user := User{Name: "event_saved_save_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Save(&user))
					s.True(user.ID > 0)
					s.Equal("event_saved_save_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saved_save_name", user1.Name)
					s.Equal("avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when update by map",
				setup: func() {
					user := User{Name: "event_saved_map_update_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Create(&user))

					res, err := query.Query[User]().Model(&user).Update(map[string]any{
						"avatar": "event_saved_map_update_avatar",
					})
					s.Nil(err)
					s.Equal(int64(1), res.RowsAffected)
					s.Equal("event_saved_map_update_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_saved_map_update_name", user1.Name)
					s.Equal("event_saved_map_update_avatar", user1.Avatar)
				},
			},
			{
				name: "not trigger when creating by slice struct",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "saved event with slice struct")
					users := []User{{Name: "event_saved_slice_name"}, {Name: "event_saved_slice_name1"}}
					s.Nil(query.Query[User]().WithContext(ctx).CreateMany(users))
				},
			},
			{
				name: "not trigger when creating by slice map",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "saved event with slice map")
					users := []map[string]any{
						{
							"Name":      "event_creating_slice_name",
							"Avatar":    "event_creating_slice_avatar",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
						{
							"Name":      "event_creating_slice_name1",
							"Avatar":    "event_creating_slice_avatar1",
							"CreatedAt": carbon.Now(),
							"UpdatedAt": carbon.Now(),
						},
					}
					s.Nil(query.Tx().WithContext(ctx).EngineQuery().Model(&User{}).Create(&users))
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestEvent_Updating() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "not trigger when create",
				setup: func() {
					user := User{Name: "event_updating_create_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.Equal("avatar", user.Avatar)
				},
			},
			{
				name: "not trigger when create by save",
				setup: func() {
					user := User{Name: "event_updating_save_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Save(&user))
					s.True(user.ID > 0)
					s.Equal("avatar", user.Avatar)
				},
			},
			{
				name: "trigger when save",
				setup: func() {
					user := User{Name: "event_updating_save_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Save(&user))

					user.Avatar = "event_updating_save_avatar"
					s.Nil(query.Query[User]().Save(&user))
					s.Equal("event_updating_save_avatar1", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_updating_save_name", user1.Name)
					s.Equal("event_updating_save_avatar1", user1.Avatar)
				},
			},
			{
				name: "trigger when update by model",
				setup: func() {
					user := User{Name: "event_updating_model_update_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Create(&user))

					res, err := query.Query[User]().Model(&user).Update(User{
						Avatar: "event_updating_model_update_avatar",
					})
					s.Nil(err)
					s.Equal(int64(1), res.RowsAffected)
					s.Equal(fmt.Sprintf("event_updating_model_update_avatar_%d", user.ID), user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_updating_model_update_name", user1.Name)
					s.Equal(fmt.Sprintf("event_updating_model_update_avatar_%d", user.ID), user1.Avatar)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestEvent_Updated() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "not trigger when create",
				setup: func() {
					user := User{Name: "event_updated_create_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.Equal("avatar", user.Avatar)
				},
			},
			{
				name: "not trigger when create by save",
				setup: func() {
					user := User{Name: "event_updated_save_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Save(&user))
					s.True(user.ID > 0)
					s.Equal("avatar", user.Avatar)
				},
			},
			{
				name: "trigger when save",
				setup: func() {
					user := User{Name: "event_updated_save_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Save(&user))

					user.Avatar = "event_updated_save_avatar"
					s.Nil(query.Query[User]().Save(&user))
					s.Equal("event_updated_save_avatar1", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_updated_save_name", user1.Name)
					s.Equal("event_updated_save_avatar", user1.Avatar)
				},
			},
			{
				name: "trigger when update by model",
				setup: func() {
					user := User{Name: "event_updated_model_update_name", Avatar: "avatar"}
					s.Nil(query.Query[User]().Create(&user))

					res, err := query.Query[User]().Model(&user).Update(User{
						Avatar: "event_updated_model_update_avatar",
					})
					s.Nil(err)
					s.Equal(int64(1), res.RowsAffected)
					s.Equal("event_updated_model_update_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_updated_model_update_name", user1.Name)
					s.Equal("event_updated_model_update_avatar", user1.Avatar)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestEvent_Deleting() {
	for _, query := range s.queries {
		s.Run("trigger", func() {
			user := User{Name: "event_deleting_name", Avatar: "event_deleting_avatar"}
			s.Nil(query.Query[User]().Create(&user))

			res, err := query.Query[User]().Delete(&user)
			s.EqualError(err, "deleting error")
			s.Nil(res)

			user1, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user1.ID > 0)
		})

		s.Run("not trigger when deleting mass records", func() {
			ctx := context.WithValue(context.Background(), "event", "deleting event with mass records")
			res, err := query.Query[User]().WithContext(ctx).Where("name", "event_deleting_name").Delete(&User{})
			s.NoError(err)
			s.Equal(int64(1), res.RowsAffected)
		})
	}
}

func (s *QueryTestSuite) TestEvent_Deleted() {
	for _, query := range s.queries {
		s.Run("trigger", func() {
			user := User{Name: "event_deleted_name", Avatar: "event_deleted_avatar"}
			s.Nil(query.Query[User]().Create(&user))

			res, err := query.Query[User]().Delete(&user)
			s.EqualError(err, "deleted error")
			s.Nil(res)

			user1, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.Nil(user1)
		})

		s.Run("not trigger when deleting mass records", func() {
			ctx := context.WithValue(context.Background(), "event", "deleted event with mass records")
			res, err := query.Query[User]().WithContext(ctx).Where("name", "event_deleted_name").Delete(&User{})
			s.NoError(err)
			s.Equal(int64(0), res.RowsAffected)
		})
	}
}

func (s *QueryTestSuite) TestEvent_ForceDeleting() {
	for _, query := range s.queries {
		s.Run("trigger", func() {
			user := User{Name: "event_force_deleting_name", Avatar: "event_force_deleting_avatar"}
			s.Nil(query.Query[User]().Create(&user))

			res, err := query.Query[User]().ForceDelete(&user)
			s.EqualError(err, "force deleting error")
			s.Nil(res)

			user1, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user1.ID > 0)
		})

		s.Run("not trigger when force deleting mass records", func() {
			ctx := context.WithValue(context.Background(), "event", "force deleting event with mass records")
			res, err := query.Query[User]().WithContext(ctx).Where("name", "event_force_deleting_name").ForceDelete(&User{})
			s.NoError(err)
			s.Equal(int64(1), res.RowsAffected)
		})
	}
}

func (s *QueryTestSuite) TestEvent_ForceDeleted() {
	for _, query := range s.queries {
		s.Run("trigger", func() {
			user := User{Name: "event_force_deleted_name", Avatar: "event_force_deleted_avatar"}
			s.Nil(query.Query[User]().Create(&user))

			res, err := query.Query[User]().ForceDelete(&user)
			s.EqualError(err, "force deleted error")
			s.Nil(res)

			user1, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.Nil(user1)
		})

		s.Run("not trigger when force deleting mass records", func() {
			ctx := context.WithValue(context.Background(), "event", "force deleted event with mass records")

			user := User{Name: "event_force_deleted_name", Avatar: "event_force_deleted_avatar"}
			s.Nil(query.Query[User]().Create(&user))

			res, err := query.Query[User]().WithContext(ctx).Where("name", "event_force_deleted_name").ForceDelete(&User{})
			s.NoError(err)
			s.Equal(int64(1), res.RowsAffected)
		})
	}
}

func (s *QueryTestSuite) TestEvent_Restored() {
	for _, query := range s.queries {
		user := User{Name: "event_restored_name", Avatar: "event_restored_avatar"}
		s.Nil(query.Query[User]().Create(&user))

		res, err := query.Query[User]().Delete(&user)
		s.NoError(err)
		s.Equal(int64(1), res.RowsAffected)

		res, err = query.Query[User]().WithTrashed().Restore(&user)
		s.NoError(err)
		s.Equal(int64(1), res.RowsAffected)
		s.Equal("event_restored_name1", user.Name)

		user1, err := query.Query[User]().Find(user.ID)
		s.Nil(err)
		s.Require().NotNil(user1)
		s.True(user1.ID > 0)
		s.Equal("event_restored_name", user1.Name)
		s.Equal("event_restored_avatar", user1.Avatar)
	}
}

func (s *QueryTestSuite) TestEvent_Restoring() {
	for _, query := range s.queries {
		user := User{Name: "event_restoring_name", Avatar: "event_restoring_avatar"}
		s.Nil(query.Query[User]().Create(&user))

		res, err := query.Query[User]().Delete(&user)
		s.NoError(err)
		s.Equal(int64(1), res.RowsAffected)

		res, err = query.Query[User]().WithTrashed().Restore(&user)
		s.NoError(err)
		s.Equal(int64(1), res.RowsAffected)
		s.Equal("event_restoring_name1", user.Name)

		user1, err := query.Query[User]().Find(user.ID)
		s.Nil(err)
		s.Require().NotNil(user1)
		s.True(user1.ID > 0)
		s.Equal("event_restoring_name", user1.Name)
		s.Equal("event_restoring_avatar", user1.Avatar)
	}
}

func (s *QueryTestSuite) TestEvent_Retrieved() {
	for _, query := range s.queries {
		user := User{Name: "event_retrieved_name"}
		s.Nil(query.Query[User]().Create(&user))
		s.True(user.ID > 0)

		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "trigger when Find",
				setup: func() {
					user1, err := query.Query[User]().Where("name", "event_retrieved_name").Find()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("event_retrieved_name1", user1.Name)
				},
			},
			{
				name: "not trigger when Find by slice struct",
				setup: func() {
					ctx := context.WithValue(context.Background(), "event", "retrieved event with slice struct")

					users, err := query.Query[User]().WithContext(ctx).Where("name", "event_retrieved_name").Get()
					s.Nil(err)
					s.Require().Equal(1, len(users))
					s.True(users[0].ID > 0)
					s.Equal("event_retrieved_name", users[0].Name)
				},
			},
			{
				name: "trigger when First",
				setup: func() {
					user1, err := query.Query[User]().Where("name", "event_retrieved_name").First()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("event_retrieved_name1", user1.Name)

					user2, err := query.Query[User]().Where("name", "event_retrieved_name1").First()
					s.Nil(err)
					s.Nil(user2)
				},
			},
			{
				name: "trigger when FirstOr",
				setup: func() {
					user1, err := query.Query[User]().Where("name", "event_retrieved_name").Find()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("event_retrieved_name1", user1.Name)
				},
			},
			{
				name: "trigger when FirstOrCreate",
				setup: func() {
					user1, err := query.Query[User]().FirstOrCreate(User{Name: "event_retrieved_name"})
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("event_retrieved_name1", user1.Name)
				},
			},
			{
				name: "trigger when FirstOrFail",
				setup: func() {
					user1, err := query.Query[User]().Where("name", "event_retrieved_name").FirstOrFail()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("event_retrieved_name1", user1.Name)
				},
			},
			{
				name: "trigger when FirstOrNew",
				setup: func() {
					user1, err := query.Query[User]().FirstOrNew(User{Name: "event_retrieved_name"})
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("event_retrieved_name1", user1.Name)
				},
			},
			{
				name: "trigger when FirstOrFail",
				setup: func() {
					user1, err := query.Query[User]().Where("name", "event_retrieved_name").FirstOrFail()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("event_retrieved_name1", user1.Name)
				},
			},
		}

		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestEvent_IsDirty() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "create",
				setup: func() {
					user := User{Name: "event_creating_IsDirty_name", Avatar: "is_dirty_avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.Equal("event_creating_IsDirty_avatar", user.Avatar)
				},
			},
			{
				name: "save",
				setup: func() {
					user := User{Name: "event_saving_IsDirty_name", Avatar: "is_dirty_avatar"}
					s.Nil(query.Query[User]().Save(&user))
					s.True(user.ID > 0)
					s.Equal("event_saving_IsDirty_avatar", user.Avatar)
				},
			},
			{
				name: "update by single column",
				setup: func() {
					user := User{Name: "event_updating_single_update_IsDirty_name", Avatar: "is_dirty_avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					res, err := query.Query[User]().Model(&user).Update("name", "event_updating_single_update_IsDirty_name1")
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)
					s.Equal("event_updating_single_update_IsDirty_name1", user.Name)
					s.Equal("event_updating_single_update_IsDirty_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_updating_single_update_IsDirty_name1", user1.Name)
					s.Equal("event_updating_single_update_IsDirty_avatar", user1.Avatar)
				},
			},
			{
				name: "update by map",
				setup: func() {
					user := User{Name: "event_updating_map_update_IsDirty_name", Avatar: "is_dirty_avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					res, err := query.Query[User]().Model(&user).Update(map[string]any{
						"name": "event_updating_map_update_IsDirty_name1",
					})
					s.Nil(err)
					s.Equal(int64(1), res.RowsAffected)
					s.Equal("event_updating_map_update_IsDirty_name1", user.Name)
					s.Equal("event_updating_map_update_IsDirty_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_updating_map_update_IsDirty_name1", user1.Name)
					s.Equal("event_updating_map_update_IsDirty_avatar", user1.Avatar)
				},
			},
			{
				name: "update by model",
				setup: func() {
					user := User{Name: "event_updating_model_update_IsDirty_name", Avatar: "is_dirty_avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					res, err := query.Query[User]().Model(&user).Update(User{
						Name: "event_updating_model_update_IsDirty_name1",
					})
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)
					s.Equal("event_updating_model_update_IsDirty_name1", user.Name)
					s.Equal("event_updating_model_update_IsDirty_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_updating_model_update_IsDirty_name1", user1.Name)
					s.Equal("event_updating_model_update_IsDirty_avatar", user1.Avatar)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestEvent_Context() {
	for _, query := range s.queries {
		user := User{Name: "event_context"}
		s.Nil(query.Query[User]().Create(&user))
		s.Equal("goravel", user.Avatar)
	}
}

func (s *QueryTestSuite) TestEvent_Query() {
	for _, query := range s.queries {
		user := User{Name: "event_query"}
		s.Nil(query.Query[User]().Create(&user))
		s.True(user.ID > 0)
		s.Equal("event_query", user.Name)

		user1, err := query.Query[User]().Where("name", "event_query1").Find()
		s.Nil(err)
		s.Require().NotNil(user1)
		s.True(user1.ID > 0)
	}
}

func (s *QueryTestSuite) TestExec() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			res, err := query.EngineQuery().Exec("INSERT INTO users (name, avatar, created_at, updated_at) VALUES ('exec_user', 'exec_avatar', '2023-03-09 18:56:33', '2023-03-09 18:56:35');")
			s.Equal(int64(1), res.RowsAffected)
			s.Nil(err)

			user, err := query.Query[User]().Where("name", "exec_user").First()
			s.Nil(err)
			s.Require().NotNil(user)
			s.True(user.ID > 0)

			res, err = query.EngineQuery().Exec(fmt.Sprintf("UPDATE users set name = 'exec_user1' where id = %d", user.ID))
			s.Equal(int64(1), res.RowsAffected)
			s.Nil(err)

			res, err = query.EngineQuery().Exec(fmt.Sprintf("DELETE FROM users where id = %d", user.ID))
			s.Equal(int64(1), res.RowsAffected)
			s.Nil(err)
		})
	}
}

func (s *QueryTestSuite) TestExists() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "exists_user", Avatar: "exists_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "exists_user", Avatar: "exists_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			exists, err := query.Query[User]().Where("name", "exists_user").Exists()
			s.Nil(err)
			s.True(exists)

			exists, err = query.Query[User]().Where("name", "no_exists_user").Exists()
			s.Nil(err)
			s.False(exists)
		})
	}
}

func (s *QueryTestSuite) TestFind() {
	for _, query := range s.queries {
		user := User{Name: "find_user"}
		s.Nil(query.Query[User]().Create(&user))
		s.True(user.ID > 0)

		user2, err := query.Query[User]().Find(user.ID)
		s.Nil(err)
		s.Require().NotNil(user2)
		s.True(user2.ID > 0)

		user3, err := query.Query[User]().FindMany([]any{user.ID})
		s.Nil(err)
		s.Equal(1, len(user3))

		user4, err := query.Query[User]().WhereIn("id", []any{user.ID}).Get()
		s.Nil(err)
		s.Equal(1, len(user4))
	}
}

func (s *QueryTestSuite) TestFindOrFail() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "success",
				setup: func() {
					user := User{Name: "find_user"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					user2, err := query.Query[User]().FindOrFail(user.ID)
					s.Nil(err)
					s.Require().NotNil(user2)
					s.True(user2.ID > 0)
				},
			},
			{
				name: "error",
				setup: func() {
					user, err := query.Query[User]().FindOrFail(10000)
					s.ErrorIs(err, errors.OrmRecordNotFound)
					s.Nil(user)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestFindOr() {
	for _, query := range s.queries {
		user := User{Name: "find_or_user"}
		s.Nil(query.Query[User]().Create(&user))
		s.True(user.ID > 0)

		// findOr returns the first matching row and leaves the callback unrun.
		callbackRan := false
		found, err := query.Query[User]().FindOr(user.ID, func() (*User, error) {
			callbackRan = true

			return nil, nil
		})
		s.Nil(err)
		s.Require().NotNil(found)
		s.Equal(user.ID, found.ID)
		s.False(callbackRan)

		// The corpus also passes a column list to findOr; the ORM's Find family takes the key as its
		// only condition, so the columns are applied with Select instead.
		selected, err := query.Query[User]().Select("name").FindOr(user.ID, func() (*User, error) {
			return nil, nil
		})
		s.Nil(err)
		s.Require().NotNil(selected)
		s.Equal("find_or_user", selected.Name)

		// findOr runs the callback when no row matches; the callback's value lands in dest.
		missing, err := query.Query[User]().FindOr(10000, func() (*User, error) {
			return &User{Name: "callback result"}, nil
		})
		s.Nil(err)
		s.Require().NotNil(missing)
		s.Equal("callback result", missing.Name)
	}
}
func (s *QueryTestSuite) TestFirst() {
	for _, query := range s.queries {
		user := User{Name: "first_user"}
		s.Nil(query.Query[User]().Create(&user))
		s.True(user.ID > 0)

		user1, err := query.Query[User]().Where("name", "first_user").First()
		s.Nil(err)
		s.Require().NotNil(user1)
		s.True(user1.ID > 0)

		// refresh connection
		config := s.additionalQuery.Driver().Pool().Writers[0]
		config.Connection = "dummy"
		mockDatabaseConfig(query.MockConfig(), config)

		people := People{Body: "first_people"}
		s.Nil(query.Query[People]().Create(&people))
		s.True(people.ID > 0)

		people1, err := query.Query[People]().WhereIn("id", []any{people.ID}).First()
		s.Nil(err)
		s.Require().NotNil(people1)
		s.True(people1.ID > 0)
	}
}

func (s *QueryTestSuite) TestFirstOr() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "not found, new one",
				setup: func() {
					user, err := query.Query[User]().Where("name", "first_or_user").FirstOr(func() (*User, error) {
						return &User{Name: "goravel"}, nil
					})
					s.Nil(err)
					s.Require().NotNil(user)
					s.Equal(uint(0), user.ID)
					s.Equal("goravel", user.Name)
				},
			},
			{
				name: "found",
				setup: func() {
					user := User{Name: "first_or_name"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					user1, err := query.Query[User]().Where("name", "first_or_name").Find()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestFirstOrCreate() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "error when empty conditions",
				setup: func() {
					user, err := query.Query[User]().FirstOrCreate()
					s.EqualError(err, errors.OrmQueryConditionRequired.Error())
					s.Nil(user)
				},
			},
			{
				name: "success",
				setup: func() {
					user, err := query.Query[User]().FirstOrCreate(User{Name: "first_or_create_user"})
					s.Nil(err)
					s.Require().NotNil(user)
					s.True(user.ID > 0)
					s.Equal("first_or_create_user", user.Name)

					user1, err := query.Query[User]().FirstOrCreate(User{Name: "first_or_create_user"})
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal(user.ID, user1.ID)

					user2, err := query.Query[User]().Where("avatar", "first_or_create_avatar").FirstOrCreate(User{Name: "user"}, User{Avatar: "first_or_create_avatar2"})
					s.Nil(err)
					s.Require().NotNil(user2)
					s.True(user2.ID > 0)
					s.True(user2.Avatar == "first_or_create_avatar2")
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestFirstOrFail() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "fail",
				setup: func() {
					user, err := query.Query[User]().Where("name", "first_or_fail_user").FirstOrFail()
					s.ErrorIs(err, errors.OrmRecordNotFound)
					s.Nil(user)
				},
			},
			{
				name: "success",
				setup: func() {
					user := User{Name: "first_or_fail_name"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.Equal("first_or_fail_name", user.Name)

					user1, err := query.Query[User]().Where("name", "first_or_fail_name").FirstOrFail()
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestFirstOrNew() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "not found, new one",
				setup: func() {
					user, err := query.Query[User]().FirstOrNew(User{Name: "first_or_new_name"})
					s.Nil(err)
					s.Require().NotNil(user)
					s.Equal(uint(0), user.ID)
					s.Equal("first_or_new_name", user.Name)
					s.Empty(user.Avatar)

					user1, err := query.Query[User]().FirstOrNew(User{Name: "first_or_new_name"}, User{Avatar: "first_or_new_avatar"})
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal(uint(0), user1.ID)
					s.Equal("first_or_new_name", user1.Name)
					s.Equal("first_or_new_avatar", user1.Avatar)
				},
			},
			{
				name: "found",
				setup: func() {
					user := User{Name: "first_or_new_name"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.Equal("first_or_new_name", user.Name)

					user1, err := query.Query[User]().FirstOrNew(User{Name: "first_or_new_name"})
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("first_or_new_name", user1.Name)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestForceDelete() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "success",
				setup: func() {
					user := User{Name: "force_delete_name"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.Equal("force_delete_name", user.Name)

					res, err := query.Query[User]().Where("name", "force_delete_name").ForceDelete(&User{})
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)
					s.Equal("force_delete_name", user.Name)

					user1, err := query.Query[User]().WithTrashed().Find(user.ID)
					s.Nil(err)
					s.Nil(user1)
				},
			},
			{
				name: "success by table",
				setup: func() {
					user := User{Name: "force_delete_name_by_table"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.Equal("force_delete_name_by_table", user.Name)

					res, err := query.EngineQuery().Table("users").Where("name", "force_delete_name_by_table").ForceDelete()
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)
					s.Equal("force_delete_name_by_table", user.Name)

					user1, err := query.Query[User]().WithTrashed().Find(user.ID)
					s.Nil(err)
					s.Nil(user1)
				},
			},
			{
				name: "success by model",
				setup: func() {
					user := User{Name: "force_delete_name_by_model"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)
					s.Equal("force_delete_name_by_model", user.Name)

					res, err := query.Query[User]().Where("name", "force_delete_name_by_model").ForceDelete()
					s.Equal(int64(1), res.RowsAffected)
					s.Nil(err)
					s.Equal("force_delete_name_by_model", user.Name)

					user1, err := query.Query[User]().WithTrashed().Find(user.ID)
					s.Nil(err)
					s.Nil(user1)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestGet() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "get_user"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1, err := query.Query[User]().WhereIn("id", []any{user.ID}).Get()
			s.Nil(err)
			s.Equal(1, len(user1))

			// refresh connection
			config := s.additionalQuery.Driver().Pool().Writers[0]
			config.Connection = "dummy"
			mockDatabaseConfig(query.MockConfig(), config)

			people := People{Body: "get_people"}
			s.Nil(query.Query[People]().Create(&people))
			s.True(people.ID > 0)

			people1, err := query.Query[People]().WhereIn("id", []any{people.ID}).Get()
			s.Nil(err)
			s.Equal(1, len(people1))

			user2, err := query.Query[User]().WhereIn("id", []any{user.ID}).Get()
			s.Nil(err)
			s.Equal(1, len(user2))
		})
	}
}

// TestAppliedScopes is the matrix the model-declared-scope matrix used to be: every read and write
// path a query offers must fold in the scopes mounted on it (AppliedScopes) — the builder-local form
// of the scopes the GlobalScope model used to declare, whose registration the port dropped.
func (s *QueryTestSuite) TestAppliedScopes() {
	prepareData := func(query *TestQuery) {
		globalScope := GlobalScope{Name: "name_scope", Avatar: "avatar_scope"}
		s.Nil(query.Query[GlobalScope]().Create(&globalScope))
		s.True(globalScope.ID > 0)

		globalScope1 := GlobalScope{Name: "name_scope", Avatar: "avatar_scope1"}
		s.Nil(query.Query[GlobalScope]().Create(&globalScope1))
		s.True(globalScope1.ID > 0)
	}

	for driver, query := range s.queries {
		s.Run(driver, func() {
			s.Run("Count", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				count, err := AppliedScopes(query.Query[GlobalScope]()).Count()
				s.Nil(err)
				s.Equal(int64(1), count)
			})

			s.Run("Cursor", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				count := 0
				for cursor := range AppliedScopes(query.Query[GlobalScope]()).Cursor() {
					count++
					var globalScope GlobalScope
					s.Nil(cursor.Scan(&globalScope))
					s.True(globalScope.ID > 0)
					s.Equal("name_scope", globalScope.Name)
				}
				s.Equal(1, count)
			})

			s.Run("Delete", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				res, err := AppliedScopes(query.Query[GlobalScope]()).Delete()
				s.Nil(err)
				s.Equal(int64(1), res.RowsAffected)

				globalScopes, err := AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Equal(0, len(globalScopes))
			})

			s.Run("Exec", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				res, err := AppliedScopes(query.Query[GlobalScope]()).Exec("delete from global_scopes")
				s.Nil(err)
				s.Equal(int64(2), res.RowsAffected)

				globalScopes, err := AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Equal(0, len(globalScopes))
			})

			s.Run("Exists", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				exists, err := AppliedScopes(query.Query[GlobalScope]()).Exists()
				s.Nil(err)
				s.True(exists)

				res, err := AppliedScopes(query.Query[GlobalScope]()).Delete()
				s.Nil(err)
				s.Equal(int64(1), res.RowsAffected)

				exists, err = AppliedScopes(query.Query[GlobalScope]()).Exists()
				s.Nil(err)
				s.False(exists)
			})

			s.Run("Find", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).Find()
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)
			})

			s.Run("FindOrFail", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).FindOrFail()
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)

				globalScope1, err := AppliedScopes(query.Query[GlobalScope]()).Where("avatar", "avatar_scope1").FindOrFail()
				s.EqualError(err, errors.OrmRecordNotFound.Error())
				s.Nil(globalScope1)
			})

			s.Run("First", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).First()
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)
			})

			s.Run("FirstOr", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).FirstOr(func() (*GlobalScope, error) {
					return nil, errors.OrmRecordNotFound
				})
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)
			})

			s.Run("FirstOrCreate", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).FirstOrCreate(User{Name: "name_scope"})
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)
			})

			s.Run("FirstOrFail", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).FirstOrFail()
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)
			})

			s.Run("FirstOrNew", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).FirstOrNew(User{Name: "name_scope"})
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)
			})

			s.Run("ForceDelete", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				// ForceDelete mirrors Laravel's Eloquent\Builder::forceDelete
				// (`return $this->query->delete()`): it skips all scopes (both
				// SoftDeletingScope and mounted ApplyScope callbacks), so both rows matching
				// the explicit where are hard-deleted even though the mounted "avatar" scope
				// would match only one of them.
				res, err := AppliedScopes(query.Query[GlobalScope]()).Where("name", "name_scope").ForceDelete()
				s.Nil(err)
				s.Equal(int64(2), res.RowsAffected)

				globalScopes, err := query.Query[GlobalScope]().WithTrashed().Get()
				s.Nil(err)
				s.Equal(0, len(globalScopes))
			})

			s.Run("Get", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScopes, err := AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Require().Equal(1, len(globalScopes))
				s.True(globalScopes[0].ID > 0)
				s.Equal("name_scope", globalScopes[0].Name)
			})

			s.Run("Paginate", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScopes, total, err := AppliedScopes(query.Query[GlobalScope]()).Paginate(1, 2)
				s.Nil(err)
				s.Require().Equal(1, len(globalScopes))
				s.True(globalScopes[0].ID > 0)
				s.Equal("name_scope", globalScopes[0].Name)
				s.Equal(int64(1), total)
			})

			s.Run("Pluck", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				var names []string
				s.Nil(AppliedScopes(query.Query[GlobalScope]()).Pluck("name", &names))
				s.Require().Equal(1, len(names))
				s.Equal("name_scope", names[0])
			})

			s.Run("Restore", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				res, err := AppliedScopes(query.Query[GlobalScope]()).Delete()
				s.Nil(err)
				s.Equal(int64(1), res.RowsAffected)

				globalScopes, err := AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Equal(0, len(globalScopes))

				res, err = AppliedScopes(query.Query[GlobalScope]()).WithTrashed().Restore()
				s.Nil(err)
				s.Equal(int64(1), res.RowsAffected)

				globalScopes, err = AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Require().Equal(1, len(globalScopes))
				s.True(globalScopes[0].ID > 0)
				s.Equal("name_scope", globalScopes[0].Name)
			})

			s.Run("Save", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope := GlobalScope{Name: "name_scope", Avatar: "avatar_scope"}
				s.Nil(AppliedScopes(query.Query[GlobalScope]()).Save(&globalScope))
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)

				globalScopes, err := AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Require().Equal(2, len(globalScopes))
				s.True(globalScopes[0].ID > 0)
				s.Equal("name_scope", globalScopes[0].Name)
				s.Equal("avatar_scope", globalScopes[0].Avatar)
				s.True(globalScopes[1].ID > 0)
				s.Equal("name_scope", globalScopes[1].Name)
				s.Equal("avatar_scope", globalScopes[1].Avatar)

				globalScope.Avatar = "avatar_scope1"
				s.Nil(AppliedScopes(query.Query[GlobalScope]()).Save(&globalScope))
				s.True(globalScope.ID > 0)
				s.Equal("avatar_scope1", globalScope.Avatar)

				globalScopes1, err := AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Require().Equal(1, len(globalScopes1))
				s.True(globalScopes1[0].ID > 0)
				s.Equal("name_scope", globalScopes1[0].Name)
				s.Equal("avatar_scope", globalScopes1[0].Avatar)
			})

			s.Run("Scan", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				var globalScopes []GlobalScope
				s.Nil(AppliedScopes(query.Query[GlobalScope]()).Raw("SELECT id, name, avatar, created_at, updated_at, deleted_at FROM global_scopes").Scan(&globalScopes))
				s.Require().Equal(2, len(globalScopes))
				s.True(globalScopes[0].ID > 0)
				s.Equal("name_scope", globalScopes[0].Name)
				s.Equal("avatar_scope", globalScopes[0].Avatar)
				s.True(globalScopes[1].ID > 0)
				s.Equal("name_scope", globalScopes[1].Name)
				s.Equal("avatar_scope1", globalScopes[1].Avatar)
			})

			s.Run("Sum", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).First()
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("name_scope", globalScope.Name)

				var sum int64
				err = AppliedScopes(query.Query[GlobalScope]()).Sum("id", &sum)
				s.Nil(err)
				s.Equal(globalScope.ID, uint(sum))
			})

			s.Run("Update", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				res, err := AppliedScopes(query.Query[GlobalScope]()).Update("avatar", "avatar_scope1")
				s.Nil(err)
				s.Equal(int64(1), res.RowsAffected)

				globalScopes, err := AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Equal(0, len(globalScopes))
			})

			s.Run("UpdateOrCreate", func() {
				query.CreateTable(TestTableGlobalScopes)
				prepareData(query)

				globalScope, err := AppliedScopes(query.Query[GlobalScope]()).UpdateOrCreate(GlobalScope{Avatar: "avatar_scope"}, GlobalScope{Avatar: "avatar_scope1"})
				s.Nil(err)
				s.Require().NotNil(globalScope)
				s.True(globalScope.ID > 0)
				s.Equal("avatar_scope1", globalScope.Avatar)

				globalScopes, err := AppliedScopes(query.Query[GlobalScope]()).Get()
				s.Nil(err)
				s.Equal(0, len(globalScopes))
			})
		})
	}
}

func (s *QueryTestSuite) TestJoin() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "join_user", Avatar: "join_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			userAddress := Address{UserID: user.ID, Name: "join_address", Province: "join_province"}
			s.Nil(query.Query[Address]().Create(&userAddress))
			s.True(userAddress.ID > 0)

			type Result struct {
				UserName        string
				UserAddressName string
			}
			var result []Result
			s.Nil(query.Query[User]().Where("users.id", user.ID).Join("left join addresses ua on users.id = ua.user_id").
				Select("users.name as user_name", "ua.name as user_address_name").Scan(&result))
			s.Require().Equal(1, len(result))
			s.Equal("join_user", result[0].UserName)
			s.Equal("join_address", result[0].UserAddressName)
		})
	}
}

func (s *QueryTestSuite) TestLockForUpdate() {
	for driver, query := range s.queries {
		if driver == sqlite.Name {
			continue
		}

		s.Run(driver, func() {
			user := User{Name: "lock_for_update_user"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			for i := 0; i < 10; i++ {
				go func() {
					tx, err := query.Tx().BeginTransaction()
					s.Nil(err)

					user1, err := tx.Query[User]().LockForUpdate().Find(user.ID)
					s.Nil(err)
					if s.NotNil(user1) {
						s.True(user1.ID > 0)
						user1.Name += "1"
						s.Nil(tx.Query[User]().Save(user1))
					}

					s.Nil(tx.Commit())
				}()
			}

			time.Sleep(2 * time.Second)

			user2, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user2)
			s.Equal("lock_for_update_user1111111111", user2.Name)
		})
	}
}

func (s *QueryTestSuite) TestOffset() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "offset_user", Avatar: "offset_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "offset_user", Avatar: "offset_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2, err := query.Query[User]().Where("name", "offset_user").Offset(1).Limit(1).Get()
			s.Nil(err)
			s.Require().True(len(user2) > 0)
			s.True(user2[0].ID > 0)
		})
	}
}

func (s *QueryTestSuite) TestOrder() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "order_user", Avatar: "order_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "order_user", Avatar: "order_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2, err := query.Query[User]().Where("name", "order_user").OrderByRaw("id desc, name asc").Get()
			s.Nil(err)
			s.Require().True(len(user2) > 0)
			s.True(user2[0].ID > 0)
		})
	}
}

func (s *QueryTestSuite) TestOrderBy() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "order_asc_user", Avatar: "order_asc_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "order_asc_user", Avatar: "order_asc_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			users1, err := query.Query[User]().Where("name", "order_asc_user").OrderBy("id").Get()
			s.Nil(err)
			s.Require().True(len(users1) == 2)
			s.True(users1[0].ID == user.ID)

			users2, err := query.Query[User]().Where("name", "order_asc_user").OrderBy("id", "DESC").Get()
			s.Nil(err)
			s.Require().True(len(users2) == 2)
			s.True(users2[0].ID == user1.ID)
		})
	}
}

func (s *QueryTestSuite) TestOrderByDesc() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "order_desc_user", Avatar: "order_desc_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "order_desc_user", Avatar: "order_desc_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			users, err := query.Query[User]().Where("name", "order_desc_user").OrderByDesc("id").Get()
			s.Nil(err)
			usersLength := len(users)
			s.True(usersLength == 2)
			s.True(users[usersLength-1].ID == user.ID)
		})
	}
}

func (s *QueryTestSuite) TestInRandomOrder() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			for i := 0; i < 30; i++ {
				user := User{Name: "random_order_user", Avatar: "random_order_avatar"}
				s.Nil(query.Query[User]().Create(&user))
				s.True(user.ID > 0)
			}

			users1, err := query.Query[User]().Where("name", "random_order_user").InRandomOrder().Get()
			s.Nil(err)
			s.True(len(users1) == 30)

			users2, err := query.Query[User]().Where("name", "random_order_user").InRandomOrder().Get()
			s.Nil(err)
			s.Require().True(len(users2) == 30)

			s.True(users1[0].ID != users2[0].ID || users1[14].ID != users2[14].ID || users1[29].ID != users2[29].ID)
		})
	}
}

func (s *QueryTestSuite) TestInTransaction() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			s.False(query.Query[User]().InTransaction())

			tx, err := query.Tx().BeginTransaction()
			s.NotNil(tx)
			s.NoError(err)

			s.True(tx.InTransaction())
			s.NoError(tx.Commit())
			s.False(query.Query[User]().InTransaction())

			tx, err = query.Tx().BeginTransaction()
			s.NotNil(tx)
			s.NoError(err)

			s.True(tx.InTransaction())
			s.NoError(tx.Rollback())
			s.False(query.Query[User]().InTransaction())
		})
	}
}

func (s *QueryTestSuite) TestPaginate() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "paginate_user", Avatar: "paginate_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "paginate_user", Avatar: "paginate_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "paginate_user", Avatar: "paginate_avatar2"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			user3 := User{Name: "paginate_user", Avatar: "paginate_avatar3"}
			s.Nil(query.Query[User]().Create(&user3))
			s.True(user3.ID > 0)

			users, _, err := query.Query[User]().Where("name", "paginate_user").Paginate(1, 3)
			s.Nil(err)
			s.Equal(3, len(users))

			users1, total1, err := query.Query[User]().Where("name", "paginate_user").Paginate(2, 3)
			s.Nil(err)
			s.Equal(1, len(users1))
			s.Equal(int64(4), total1)

			users2, total2, err := query.Query[User]().Where("name", "paginate_user").Paginate(1, 3)
			s.Nil(err)
			s.Equal(3, len(users2))
			s.Equal(int64(4), total2)

			var users3 []User
			var total3 int64
			s.Nil(query.EngineQuery().Table("users").Where("name", "paginate_user").Paginate(1, 3, &users3, &total3))
			s.Equal(3, len(users3))
			s.Equal(int64(4), total3)

			// Fix: https://github.com/goravel/goravel/issues/842
			users4, total4, err := query.Query[User]().Select("name as name", "avatar").Where("name", "paginate_user").Paginate(1, 3)
			s.Nil(err)
			s.Equal(3, len(users4))
			s.Equal(int64(4), total4)

			users5, total5, err := query.Query[User]().Select("name as name").Where("name", "paginate_user").Paginate(1, 3)
			s.Nil(err)
			s.Equal(3, len(users5))
			s.Equal(int64(4), total5)

			users6, total6, err := query.Query[User]().Select("name as name").Where("name", "paginate_user").Paginate(1, 3)
			s.Nil(err)
			s.Equal(3, len(users6))
			s.Equal(int64(4), total6)
		})
	}
}

func (s *QueryTestSuite) TestPluck() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "pluck_user", Avatar: "pluck_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "pluck_user", Avatar: "pluck_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			var avatars []string
			s.Nil(query.Query[User]().Where("name", "pluck_user").Pluck("avatar", &avatars))
			s.Require().Equal(2, len(avatars))
			s.Equal("pluck_avatar", avatars[0])
			s.Equal("pluck_avatar1", avatars[1])
		})
	}
}

func (s *QueryTestSuite) TestHasOne() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := &User{
				Name: "has_one_name",
			}

			s.Nil(query.Query[User]().Create(user))
			s.True(user.ID > 0)
			addr := &Address{Name: "has_one_address"}
			s.Nil(query.Tx().HasOne[Address](user, "Address").Save(addr))
			user.Address = addr
			s.True(user.Address.ID > 0)

			user1, err := query.Query[User]().With("Address").Where("name", "has_one_name").First()
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user.ID > 0)
			s.True(user.Address.ID > 0)
		})
	}
}

func (s *QueryTestSuite) TestHasOneMorph() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := &User{
				Name: "has_one_morph_name",
			}
			s.Nil(query.Query[User]().Create(user))
			s.True(user.ID > 0)
			userHouse := &House{Name: "has_one_morph_house"}
			s.Nil(query.Tx().MorphOne[House](user, "House").Save(userHouse))
			user.House = userHouse
			s.True(user.House.ID > 0)

			user1, err := query.Query[User]().With("House").Where("name", "has_one_morph_name").First()
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user.ID > 0)
			s.True(user.Name == "has_one_morph_name")
			s.True(user.House.ID > 0)
			s.True(user.House.Name == "has_one_morph_house")

			house, err := query.Query[House]().Where("name", "has_one_morph_house").Where("houseable_type", "users").Where("houseable_id", user.ID).First()
			s.Nil(err)
			s.Require().NotNil(house)
			s.True(house.ID > 0)
		})
	}
}

func (s *QueryTestSuite) TestHasMany() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := &User{
				Name: "has_many_name",
			}

			s.Nil(query.Query[User]().Create(user))
			s.True(user.ID > 0)
			books := []Book{
				{Name: "has_many_book1"},
				{Name: "has_many_book2"},
			}
			s.Nil(query.Tx().HasMany[Book](user, "Books").SaveMany(books))
			user.Books = []*Book{&books[0], &books[1]}
			s.True(user.Books[0].ID > 0)
			s.True(user.Books[1].ID > 0)

			user1, err := query.Query[User]().With("Books").Where("name", "has_many_name").First()
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user.ID > 0)
			s.True(len(user.Books) == 2)
		})
	}
}

func (s *QueryTestSuite) TestHasManyMorph() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := &User{
				Name: "has_many_morph_name",
			}
			s.Nil(query.Query[User]().Create(user))
			s.True(user.ID > 0)
			userPhones := []Phone{
				{Name: "has_many_morph_phone1"},
				{Name: "has_many_morph_phone2"},
			}
			s.Nil(query.Tx().MorphMany[Phone](user, "Phones").SaveMany(userPhones))
			user.Phones = []*Phone{&userPhones[0], &userPhones[1]}
			s.True(user.Phones[0].ID > 0)
			s.True(user.Phones[1].ID > 0)

			user1, err := query.Query[User]().With("Phones").Where("name", "has_many_morph_name").First()
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user.ID > 0)
			s.True(user.Name == "has_many_morph_name")
			s.Require().True(len(user.Phones) == 2)
			s.True(user.Phones[0].Name == "has_many_morph_phone1")
			s.True(user.Phones[1].Name == "has_many_morph_phone2")

			phones, err := query.Query[Phone]().Where("name", "like", "has_many_morph_phone%").Where("phoneable_type", "users").Where("phoneable_id", user.ID).Get()
			s.Nil(err)
			s.True(len(phones) == 2)
		})
	}
}

func (s *QueryTestSuite) TestManyToMany() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := &User{
				Name: "many_to_many_name",
			}

			s.Nil(query.Query[User]().Create(user))
			s.True(user.ID > 0)
			roles := []Role{
				{Name: "many_to_many_role1"},
				{Name: "many_to_many_role2"},
			}
			s.Nil(query.Tx().Many2Many[Role](user, "Roles").SaveMany(roles))
			user.Roles = []*Role{&roles[0], &roles[1]}
			s.True(user.Roles[0].ID > 0)
			s.True(user.Roles[1].ID > 0)

			user1, err := query.Query[User]().With("Roles").Where("name", "many_to_many_name").First()
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user.ID > 0)
			s.True(len(user.Roles) == 2)

			role, err := query.Query[Role]().With("Users").Where("name", "many_to_many_role1").First()
			s.Nil(err)
			s.Require().NotNil(role)
			s.True(role.ID > 0)
			s.Require().True(len(role.Users) == 1)
			s.Equal("many_to_many_name", role.Users[0].Name)
		})
	}
}

func (s *QueryTestSuite) TestManyToManyUpdateWithAssociations() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			tests := []struct {
				name  string
				setup func()
			}{
				{
					name: "Select(Associations).Update only appends new m2m relations, does not remove existing ones",
					setup: func() {
						// Step 1: create user with role A and role B
						roles := []Role{
							{Name: "m2m_update_role_a"},
							{Name: "m2m_update_role_b"},
						}
						user := &User{
							Name: "m2m_update_user",
						}
						s.Nil(query.Query[User]().Create(user))
						s.True(user.ID > 0)
						s.Nil(query.Tx().Many2Many[Role](user, "Roles").SaveMany(roles))
						roleA, roleB := &roles[0], &roles[1]
						user.Roles = []*Role{roleA, roleB}
						s.True(roleA.ID > 0)
						s.True(roleB.ID > 0)

						// Step 2: reload and confirm 2 roles
						userLoaded, err := query.Query[User]().With("Roles").Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(userLoaded)
						s.Len(userLoaded.Roles, 2)

						// Step 3: update user with only role C (remove A and B from slice)
						roleC := &Role{Name: "m2m_update_role_c"}
						s.Nil(query.Tx().Many2Many[Role](userLoaded, "Roles").Save(roleC))
						userLoaded.Roles = append(userLoaded.Roles, roleC)

						// Step 4: reload and assert that A and B are still linked (not deleted), C is added
						userAfterUpdate, err := query.Query[User]().With("Roles").Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(userAfterUpdate)
						s.Len(userAfterUpdate.Roles, 3)

						roleNames := make([]string, 0, len(userAfterUpdate.Roles))
						for _, r := range userAfterUpdate.Roles {
							roleNames = append(roleNames, r.Name)
						}
						// A and B should still be present — only append, no delete
						s.Contains(roleNames, "m2m_update_role_a")
						s.Contains(roleNames, "m2m_update_role_b")
						// C should have been appended
						s.Contains(roleNames, "m2m_update_role_c")
					},
				},
				{
					name: "Select(Associations).Update updates main fields and associations",
					setup: func() {
						user := &User{
							Name: "m2m_update_field_user",
						}
						s.Nil(query.Query[User]().Create(user))
						s.True(user.ID > 0)
						role := &Role{Name: "m2m_update_field_role"}
						s.Nil(query.Tx().Many2Many[Role](user, "Roles").Save(role))
						user.Roles = []*Role{role}

						// Select("name", Associations) updates only the name column AND associations.
						user.Name = "m2m_update_field_user_updated"
						_, err := query.Query[User]().Model(user).Select("name").Update(user)
						s.Nil(err)

						userLoaded, err := query.Query[User]().Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(userLoaded)
						s.Equal("m2m_update_field_user_updated", userLoaded.Name)
					},
				},
				{
					name: "Update without Select(Associations) does not touch m2m relations",
					setup: func() {
						roleA := &Role{Name: "m2m_no_select_role_a"}
						user := &User{
							Name: "m2m_no_select_user",
						}
						s.Nil(query.Query[User]().Create(user))
						s.True(user.ID > 0)
						s.Nil(query.Tx().Many2Many[Role](user, "Roles").Save(roleA))
						user.Roles = []*Role{roleA}
						s.True(roleA.ID > 0)

						// Update user with a different role slice but without Select(Associations)
						roleB := &Role{Name: "m2m_no_select_role_b"}
						user.Roles = []*Role{roleB}
						_, err := query.Query[User]().Model(user).Update(user)
						s.Nil(err)

						// The m2m pivot table should be unchanged — role A still linked, role B not added
						userLoaded, err := query.Query[User]().With("Roles").Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(userLoaded)
						s.Require().Len(userLoaded.Roles, 1)
						s.Equal("m2m_no_select_role_a", userLoaded.Roles[0].Name)
					},
				},
			}

			for _, test := range tests {
				s.Run(test.name, func() {
					test.setup()
				})
			}
		})
	}
}

func (s *QueryTestSuite) TestLimit() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "limit_user", Avatar: "limit_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "limit_user", Avatar: "limit_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2, err := query.Query[User]().Where("name", "limit_user").Limit(1).Get()
			s.Nil(err)
			s.Require().True(len(user2) > 0)
			s.True(user2[0].ID > 0)
		})
	}
}

func (s *QueryTestSuite) TestLoad() {
	for _, query := range s.queries {
		user := User{Name: "load_user"}
		s.Nil(query.Query[User]().Create(&user))
		s.True(user.ID > 0)
		addr := &Address{Name: "load_address"}
		s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
		user.Address = addr
		book0 := &Book{Name: "load_book0"}
		s.Nil(query.Query[Book]().Create(book0))
		author := &Author{Name: "load_book0_author"}
		s.Nil(query.Tx().HasOne[Author](book0, "Author").Save(author))
		book0.Author = author
		books := []Book{*book0, {Name: "load_book1"}}
		s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
		user.Books = []*Book{&books[0], &books[1]}
		roles := []Role{{Name: "load_role0"}, {Name: "load_role1"}}
		s.Nil(query.Tx().Many2Many[Role](&user, "Roles").SaveMany(roles))
		user.Roles = []*Role{&roles[0], &roles[1]}
		s.True(user.Address.ID > 0)
		s.True(user.Books[0].ID > 0)
		s.True(user.Books[1].ID > 0)
		s.True(user.Books[0].Author.ID > 0)
		s.True(user.Roles[0].ID > 0)
		s.True(user.Roles[1].ID > 0)

		tests := []struct {
			description string
			setup       func(description string)
		}{
			{
				description: "simple load relationship",
				setup: func(description string) {
					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Nil(user1.Address)
					s.True(len(user1.Books) == 0)
					s.Nil(query.Query[User]().Load(user1, "Address"))
					s.True(user1.Address.ID > 0)
					s.True(len(user1.Books) == 0)
					s.Nil(query.Query[User]().Load(user1, "Books"))
					s.True(user1.Address.ID > 0)
					s.True(len(user1.Books) == 2)
				},
			},
			{
				description: "load relationship with simple condition",
				setup: func(description string) {
					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Nil(user1.Address)
					s.Equal(0, len(user1.Books))
					s.Nil(query.Query[User]().Load(user1, "Books", contractsorm.Rel[Book](func(query contractsorm.Query[Book]) contractsorm.Query[Book] {
						return query.Where("name", "load_book0")
					})))
					s.True(user1.ID > 0)
					s.Nil(user1.Address)
					s.Equal(1, len(user1.Books))
					s.Equal("load_book0", user.Books[0].Name)
				},
			},
			{
				description: "load relationship with func condition",
				setup: func(description string) {
					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Nil(user1.Address)
					s.Equal(0, len(user1.Books))
					s.Nil(query.Query[User]().Load(user1, "Books", contractsorm.Rel[Book](func(query contractsorm.Query[Book]) contractsorm.Query[Book] {
						return query.Where("name", "load_book0")
					})))
					s.True(user1.ID > 0)
					s.Nil(user1.Address)
					s.Equal(1, len(user1.Books))
					s.Equal("load_book0", user.Books[0].Name)
				},
			},
			{
				description: "load nested relationship",
				setup: func(description string) {
					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Equal("load_user", user1.Name)
					s.Nil(query.Query[User]().Load(user1, "Books.Author"))
					s.True(user1.Books[0].ID > 0)
					s.Equal("load_book0", user1.Books[0].Name)
					s.True(user1.Books[0].Author.ID > 0)
					s.Equal("load_book0_author", user1.Books[0].Author.Name)
					s.True(user1.Books[1].ID > 0)
					s.Equal("load_book1", user1.Books[1].Name)
					s.Nil(user1.Books[1].Author)
					s.Nil(query.Query[User]().Load(user1, "Roles.Users"))
					s.Equal("load_role0", user1.Roles[0].Name)
					s.Equal("load_user", user1.Roles[0].Users[0].Name)
					s.Equal("load_role1", user1.Roles[1].Name)
				},
			},
			{
				description: "unconstrained load binds the relation to its own parent",
				setup: func(description string) {
					// A second user, so the table holds more than one row. The receiver query carries
					// no Where: this is the plain lazy-load form that used to re-read the table
					// unconstrained and attach the first row's books to whichever model was passed.
					other := User{Name: "load_other_user"}
					s.Nil(query.Query[User]().Create(&other))
					s.True(other.ID > 0)
					otherBook := &Book{Name: "load_other_book"}
					s.Nil(query.Tx().HasMany[Book](&other, "Books").Save(otherBook))

					target, err := query.Query[User]().Find(other.ID)
					s.Nil(err)
					s.Require().NotNil(target)
					s.Equal("load_other_user", target.Name)
					s.Equal(0, len(target.Books))

					s.Nil(query.Query[User]().Load(target, "Books"))
					s.Equal(other.ID, target.ID)
					s.Equal("load_other_user", target.Name)
					s.Require().Len(target.Books, 1)
					s.Equal("load_other_book", target.Books[0].Name)
				},
			},
			{
				description: "error when relation is empty",
				setup: func(description string) {
					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.True(user1.ID > 0)
					s.Nil(user1.Address)
					s.Equal(0, len(user1.Books))
					s.EqualError(query.Query[User]().Load(user1, ""), errors.OrmQueryEmptyRelation.Error())
				},
			},
			{
				description: "error when id is nil",
				setup: func(description string) {
					type UserNoID struct {
						Name   string
						Avatar string
					}
					var userNoID UserNoID
					s.EqualError(query.Query[UserNoID]().Load(&userNoID, "Book"), errors.OrmQueryEmptyId.Error())
				},
			},
		}
		for _, test := range tests {
			s.Run(test.description, func() {
				test.setup(test.description)
			})
		}
	}
}

func (s *QueryTestSuite) TestLoadMissing() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "load_missing_user"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)
			addr := &Address{Name: "load_missing_address"}
			s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
			user.Address = addr
			books := []Book{{Name: "load_missing_book0"}, {Name: "load_missing_book1"}}
			s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
			user.Books = []*Book{&books[0], &books[1]}
			s.True(user.Address.ID > 0)
			s.True(user.Books[0].ID > 0)
			s.True(user.Books[1].ID > 0)

			tests := []struct {
				description string
				setup       func(description string)
			}{
				{
					description: "load when missing",
					setup: func(description string) {
						user1, err := query.Query[User]().Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(user1)
						s.True(user1.ID > 0)
						s.Nil(user1.Address)
						s.True(len(user1.Books) == 0)
						s.Nil(query.Query[User]().LoadMissing(user1, "Address"))
						s.True(user1.Address.ID > 0)
						s.True(len(user1.Books) == 0)
						s.Nil(query.Query[User]().LoadMissing(user1, "Books"))
						s.True(user1.Address.ID > 0)
						s.True(len(user1.Books) == 2)
					},
				},
				{
					description: "don't load when not missing",
					setup: func(description string) {
						user1, err := query.Query[User]().WithRel[Book]("Books", func(query contractsorm.Query[Book]) contractsorm.Query[Book] {
							return query.Where("name", "load_missing_book0")
						}).Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(user1)
						s.True(user1.ID > 0)
						s.Nil(user1.Address)
						s.True(len(user1.Books) == 1)
						s.Nil(query.Query[User]().LoadMissing(user1, "Address"))
						s.True(user1.Address.ID > 0)
						s.Nil(query.Query[User]().LoadMissing(user1, "Books"))
						s.True(len(user1.Books) == 1)
					},
				},
			}
			for _, test := range tests {
				test.setup(test.description)
			}
		})
	}
}

func (s *QueryTestSuite) TestModel() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			// model is valid
			user := User{Name: "model_user"}
			s.Nil(query.Query[User]().Model(&User{}).Create(&user))
			s.True(user.ID > 0)

			// model is invalid
			user1 := User{Name: "model_user"}
			s.EqualError(query.EngineQuery().Model("users").Create(&user1), "string: Table not set, please add a TableName() method returning the table name")
		})
	}
}

func (s *QueryTestSuite) TestRaw() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "raw_user", Avatar: "raw_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			var user1 User
			s.Nil(query.Query[User]().Raw("SELECT id, name FROM users WHERE name = ?", "raw_user").Scan(&user1))
			s.True(user1.ID > 0)
			s.Equal("raw_user", user1.Name)
			s.Empty(user1.Avatar)
		})
	}
}

func (s *QueryTestSuite) TestReuse() {
	for _, query := range s.queries {
		users := []User{{Name: "reuse_user", Avatar: "reuse_avatar"}, {Name: "reuse_user1", Avatar: "reuse_avatar1"}}
		s.Nil(query.Query[User]().CreateMany(users))
		s.True(users[0].ID > 0)
		s.True(users[1].ID > 0)

		q := query.Query[User]().Where("name", "reuse_user")

		users1, err := q.Where("avatar", "reuse_avatar").Find()
		s.Nil(err)
		s.Require().NotNil(users1)
		s.True(users1.ID > 0)

		users2, err := q.Where("avatar", "reuse_avatar1").Find()
		s.Nil(err)
		s.Nil(users2)

		users3, err := query.Query[User]().Where("avatar", "reuse_avatar1").Find()
		s.Nil(err)
		s.Require().NotNil(users3)
		s.True(users3.ID > 0)
	}
}

func (s *QueryTestSuite) TestSave() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "success when create",
				setup: func() {
					user := User{
						Name:   "save_create_user",
						Avatar: "save_create_avatar",
						House:  &House{Name: "save_create_house"},
					}
					s.Nil(query.Query[User]().Save(&user))
					s.True(user.ID > 0)
					s.True(user.House.ID == 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("save_create_user", user1.Name)
				},
			},
			{
				name: "success when create with Select",
				setup: func() {
					// Select no longer auto-creates relations; create the House
					// explicitly via Relation().Save after the parent Save.
					user := User{
						Name:   "save_create_with_select_user",
						Avatar: "save_create_with_select_avatar",
					}
					s.Nil(query.Query[User]().Select("Name").Save(&user))
					s.True(user.ID > 0)

					house := &House{Name: "save_create_with_select_house"}
					s.Nil(query.Tx().MorphOne[House](&user, "House").Save(house))
					user.House = house
					s.True(user.House.ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("save_create_with_select_user", user1.Name)
					s.Empty(user1.Avatar)

					house1, err := query.Query[House]().Find(user.House.ID)
					s.Nil(err)
					s.Require().NotNil(house1)
					s.Equal("save_create_with_select_house", house1.Name)
				},
			},
			{
				name: "success when create with Omit",
				setup: func() {
					user := User{
						Name:   "save_create_with_omit_user",
						Avatar: "save_create_with_omit_avatar",
						House:  &House{Name: "save_create_with_omit_house"},
					}
					s.Nil(query.Query[User]().Omit("House").Save(&user))
					s.True(user.ID > 0)
					s.True(user.House.ID == 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("save_create_with_omit_user", user1.Name)
					s.Equal("save_create_with_omit_avatar", user1.Avatar)
				},
			},
			{
				name: "success when update",
				setup: func() {
					user := User{Name: "save_update_user", Avatar: "save_update_avatar"}
					s.Nil(query.Query[User]().Create(&user))
					s.True(user.ID > 0)

					user.Name = "save_update_user1"
					s.Nil(query.Query[User]().Save(&user))

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("save_update_user1", user1.Name)
				},
			},
			{
				name: "success when update with Select",
				setup: func() {
					user := User{
						Name:   "save_update_with_select_user",
						Avatar: "save_update_with_select_avatar",
					}
					s.Nil(query.Query[User]().Select("Name", "Avatar").Create(&user))
					s.True(user.ID > 0)
					s.Nil(user.House)

					user.Name = "save_update_with_select_user1"
					s.Nil(query.Query[User]().Select("Name").Save(&user))

					// Relations are no longer auto-created via Select; create
					// the House explicitly through the relation writer.
					house := &House{Name: "save_update_with_select_house"}
					s.Nil(query.Tx().MorphOne[House](&user, "House").Save(house))
					user.House = house
					s.True(user.House.ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("save_update_with_select_user1", user1.Name)

					house1, err := query.Query[House]().Find(user.House.ID)
					s.Nil(err)
					s.Require().NotNil(house1)
					s.Equal("save_update_with_select_house", house1.Name)
				},
			},
			{
				name: "success when update with Omit",
				setup: func() {
					// Create the parent and seed Address via the relation writer
					// (Select no longer auto-creates relations).
					user := User{
						Name:   "save_update_with_omit_user",
						Avatar: "save_update_with_omit_avatar",
					}
					s.Nil(query.Query[User]().Select("Name", "Avatar").Create(&user))
					s.True(user.ID > 0)

					address := &Address{Name: "save_update_with_omit_address"}
					s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(address))
					user.Address = address
					s.True(user.Address.ID > 0)
					s.Nil(user.House)

					user.Name = "save_update_with_omit_user1"
					user.Address.Name = "save_update_with_omit_address1"
					s.Nil(query.Query[User]().Omit("Avatar").Save(&user))

					// Omit no longer auto-saves other relations; create the
					// House explicitly via the relation writer.
					house := &House{Name: "save_update_with_omit_house"}
					s.Nil(query.Tx().MorphOne[House](&user, "House").Save(house))
					user.House = house
					s.True(user.House.ID > 0)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("save_update_with_omit_user1", user1.Name)

					address1, err := query.Query[Address]().Find(user.Address.ID)
					s.Nil(err)
					s.Require().NotNil(address1)
					s.Equal("save_update_with_omit_address", address1.Name)

					house1, err := query.Query[House]().Find(user.House.ID)
					s.Nil(err)
					s.Require().NotNil(house1)
					s.Equal("save_update_with_omit_house", house1.Name)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestSaveQuietly() {
	for _, query := range s.queries {
		user := User{Name: "event_save_quietly_name", Avatar: "save_quietly_avatar"}
		s.Nil(query.Query[User]().SaveQuietly(&user))
		s.True(user.ID > 0)
		s.Equal("event_save_quietly_name", user.Name)
		s.Equal("save_quietly_avatar", user.Avatar)

		user1, err := query.Query[User]().Find(user.ID)
		s.Nil(err)
		s.Require().NotNil(user1)
		s.Equal("event_save_quietly_name", user1.Name)
		s.Equal("save_quietly_avatar", user1.Avatar)
	}
}

func (s *QueryTestSuite) TestScope() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			users := []User{{Name: "scope_user", Avatar: "scope_avatar"}, {Name: "scope_user1", Avatar: "scope_avatar1"}}
			s.Nil(query.Query[User]().CreateMany(users))
			s.True(users[0].ID > 0)
			s.True(users[1].ID > 0)

			users1, err := query.Query[User]().Scopes(paginator[User]("1", "1")).Get()
			s.Nil(err)

			s.Require().Equal(1, len(users1))
			s.True(users1[0].ID > 0)
		})
	}
}

func (s *QueryTestSuite) TestSelect() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "select_user", Avatar: "select_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "select_user", Avatar: "select_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "select_user1", Avatar: "select_avatar1"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			// The drivers report COUNT as a number and the row decoder refuses to stringify a numeric
			// source into a string field, so the field is numeric: a COUNT column cannot fill a string.
			// The suite's own Count() path yields int64 for the same reason.
			type Result struct {
				Name  string
				Count int
			}
			var result []Result
			// Select takes one expression per argument: a comma inside a single string is one identifier,
			// not a list. Laravel renders this call as `select "name, count(avatar)" as "count"` and the
			// database rejects it, so the aggregate goes through SelectRaw. Oracle-confirmed 2026-10-18.
			s.Nil(query.Query[User]().Select("name").SelectRaw("count(avatar) as count").WhereIn("id", []any{user.ID, user1.ID, user2.ID}).GroupBy("name").Scan(&result))
			s.Require().Equal(2, len(result))
			s.Equal("select_user", result[0].Name)
			s.Equal(2, result[0].Count)
			s.Equal("select_user1", result[1].Name)
			s.Equal(1, result[1].Count)

			var result1 []Result
			s.Nil(query.Query[User]().Select("name").SelectRaw("count(avatar) as count").GroupBy("name").Having("name = ?", "select_user").Scan(&result1))

			s.Require().Equal(1, len(result1))
			s.Equal("select_user", result1[0].Name)
			s.Equal(2, result1[0].Count)
		})
	}
}

func (s *QueryTestSuite) TestSelectRaw() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "select_user", Avatar: "select_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "select_user", Avatar: "select_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "select_user1", Avatar: "select_avatar1"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			type Result struct {
				Name string
				Bio  string
			}
			var result []Result
			s.Nil(query.Query[User]().SelectRaw("name, COALESCE(bio,?) as bio", "a").WhereIn("id", []any{user.ID, user1.ID, user2.ID}).Scan(&result))
			s.Require().Equal(3, len(result))
			s.Equal("select_user", result[0].Name)
			s.Equal("a", result[0].Bio)
			s.Equal("select_user", result[1].Name)
			s.Equal("a", result[1].Bio)
			s.Equal("select_user1", result[2].Name)
			s.Equal("a", result[2].Bio)
		})
	}
}

func (s *QueryTestSuite) TestSharedLock() {
	for driver, query := range s.queries {
		if driver == sqlite.Name {
			continue
		}

		s.Run(driver, func() {
			user := User{Name: "shared_lock_user"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			tx, err := query.Tx().BeginTransaction()
			s.Nil(err)
			user1, err := tx.Query[User]().SharedLock().Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user1.ID > 0)

			user2, err := query.Query[User]().SharedLock().Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user2)
			s.True(user2.ID > 0)

			user1.Name += "1"
			s.Nil(tx.Query[User]().Save(user1))

			s.Nil(tx.Commit())

			user3, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user3)
			s.Equal("shared_lock_user1", user3.Name)
		})
	}
}

func (s *QueryTestSuite) TestSoftDelete() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "soft_delete_user", Avatar: "soft_delete_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			res, err := query.Query[User]().Where("name", "soft_delete_user").Delete(&User{})
			s.Equal(int64(1), res.RowsAffected)
			s.Nil(err)

			user1, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.Nil(user1)

			user2, err := query.Query[User]().WithTrashed().Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user2)
			s.True(user2.ID > 0)

			res, err = query.Query[User]().Where("name", "soft_delete_user").ForceDelete(&User{})
			s.Equal(int64(1), res.RowsAffected)
			s.Nil(err)

			user3, err := query.Query[User]().WithTrashed().Find(user.ID)
			s.Nil(err)
			s.Nil(user3)
		})
	}
}

func (s *QueryTestSuite) TestRestore() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			users := []User{
				{Name: "restore_user1", Avatar: "restore_avatar"},
				{Name: "restore_user2", Avatar: "restore_avatar"},
				{Name: "restore_user3", Avatar: "restore_avatar"},
				{Name: "restore_user4", Avatar: "restore_avatar"},
			}
			s.NoError(query.Query[User]().CreateMany(users))
			s.True(users[0].ID > 0)
			s.True(users[1].ID > 0)
			s.True(users[2].ID > 0)
			s.True(users[3].ID > 0)

			res, err := query.Query[User]().Where("avatar", "restore_avatar").Delete(&User{})
			s.Equal(int64(4), res.RowsAffected)
			s.NoError(err)

			res, err = query.Query[User]().Where("name", "restore_user1").Restore(&User{})
			s.Equal(int64(1), res.RowsAffected)
			s.NoError(err)

			res, err = query.Query[User]().WithTrashed().Where("name", "restore_user2").Restore()
			s.Equal(int64(1), res.RowsAffected)
			s.NoError(err)

			res, err = query.Query[User]().Model(&users[2]).Restore()
			s.Equal(int64(1), res.RowsAffected)
			s.NoError(err)

			res, err = query.Query[User]().WithTrashed().Restore(&users[3])
			s.Equal(int64(1), res.RowsAffected)
			s.NoError(err)

			count, err := query.Query[User]().Where("avatar", "restore_avatar").Count()
			s.NoError(err)
			s.Equal(int64(4), count)
		})
	}
}

func (s *QueryTestSuite) TestSum() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "count_user", Avatar: "count_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "count_user", Avatar: "count_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			var sum int64
			err := query.Query[User]().Sum("id", &sum)
			s.Nil(err)
			s.Equal(int64(3), sum)

			err = query.Query[User]().Sum("id", nil)
			s.Error(err)
		})
	}
}

func (s *QueryTestSuite) TestAvg() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "avg_user", Avatar: "avg_avatar", Ratio: 10}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "avg_user", Avatar: "avg_avatar1", Ratio: 20}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			var avg float64
			err := query.Query[User]().Avg("ratio", &avg)
			s.Nil(err)
			s.Equal(float64(15), avg)

			err = query.Query[User]().Where("id", user.ID).Avg("ratio", nil)
			s.Error(err)
		})
	}
}

func (s *QueryTestSuite) TestMin() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "min_user", Avatar: "min_avatar", Ratio: 11}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "min_user", Avatar: "min_avatar1", Ratio: 9}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "min_user", Avatar: "min_avatar2", Ratio: 10}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			var min int64
			err := query.Query[User]().Min("ratio", &min)
			s.Nil(err)
			s.Equal(int64(9), min)

			err = query.Query[User]().Min("ratio", nil)
			s.Error(err)
		})
	}
}

func (s *QueryTestSuite) TestMax() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "max_user", Avatar: "max_avatar", Ratio: 10}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "max_user", Avatar: "max_avatar1", Ratio: 20}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "max_user", Avatar: "max_avatar2", Ratio: 30}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			var max int64
			err := query.Query[User]().Max("ratio", &max)
			s.Nil(err)
			s.Equal(int64(30), max)

			err = query.Query[User]().Max("ratio", nil)
			s.Error(err)
		})
	}
}

func (s *QueryTestSuite) TestToSql() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			switch driver {
			case postgres.Name:
				s.Equal("select * from \"users\" where \"id\" = $1 and \"users\".\"deleted_at\" is null", query.Query[User]().Where("id", 1).ToSql().Find())
			case sqlserver.Name:
				s.Equal("select * from [users] where [id] = @p1 and [users].[deleted_at] is null", query.Query[User]().Where("id", 1).ToSql().Find())
			case mysql.Name:
				s.Equal("select * from `users` where `id` = ? and `users`.`deleted_at` is null", query.Query[User]().Where("id", 1).ToSql().Find())
			case sqlite.Name:
				s.Equal("select * from \"users\" where \"id\" = ? and \"users\".\"deleted_at\" is null", query.Query[User]().Where("id", 1).ToSql().Find())
			}
		})
	}
}

func (s *QueryTestSuite) TestToRawSql() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			switch driver {
			case postgres.Name:
				s.Equal("select * from \"users\" where \"id\" = 1 and \"users\".\"deleted_at\" is null", query.Query[User]().Where("id", 1).ToRawSql().Find())
			case sqlserver.Name:
				s.Equal("select * from [users] where [id] = 1 and [users].[deleted_at] is null", query.Query[User]().Where("id", 1).ToRawSql().Find())
			case mysql.Name:
				s.Equal("select * from `users` where `id` = 1 and `users`.`deleted_at` is null", query.Query[User]().Where("id", 1).ToRawSql().Find())
			case sqlite.Name:
				s.Equal("select * from \"users\" where \"id\" = 1 and \"users\".\"deleted_at\" is null", query.Query[User]().Where("id", 1).ToRawSql().Find())
			}
		})
	}
}

func (s *QueryTestSuite) TestTransactionSuccess() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "transaction_success_user", Avatar: "transaction_success_avatar"}
			user1 := User{Name: "transaction_success_user1", Avatar: "transaction_success_avatar1"}
			tx, err := query.Tx().BeginTransaction()
			s.Nil(err)
			s.Nil(tx.Query[User]().Create(&user))
			s.Nil(tx.Query[User]().Create(&user1))
			s.Nil(tx.Commit())

			user2, err := query.Query[User]().Find(user.ID)
			s.Nil(err)
			s.NotNil(user2)
			user3, err := query.Query[User]().Find(user1.ID)
			s.Nil(err)
			s.NotNil(user3)
		})
	}
}

func (s *QueryTestSuite) TestTransactionError() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "transaction_error_user", Avatar: "transaction_error_avatar"}
			user1 := User{Name: "transaction_error_user1", Avatar: "transaction_error_avatar1"}
			tx, err := query.Tx().BeginTransaction()
			s.Nil(err)
			s.Nil(tx.Query[User]().Create(&user))
			s.Nil(tx.Query[User]().Create(&user1))
			s.Nil(tx.Rollback())

			users, err := query.Query[User]().Where("name", "transaction_error_user").OrWhere("name", "transaction_error_user1").Get()
			s.Nil(err)
			s.Equal(0, len(users))
		})
	}
}

func (s *QueryTestSuite) TestUpdate() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "update single column, success",
				setup: func() {
					users := []User{{Name: "updates_single_name", Avatar: "updates_single_avatar"}, {Name: "updates_single_name", Avatar: "updates_single_avatar1"}}
					s.Nil(query.Query[User]().CreateMany(users))
					s.True(users[0].ID > 0)
					s.True(users[1].ID > 0)

					res, err := query.Query[User]().Where("name", "updates_single_name").Update("avatar", "update_single_avatar2")
					s.Equal(int64(2), res.RowsAffected)
					s.Nil(err)

					user2, err := query.Query[User]().Find(users[0].ID)
					s.Nil(err)
					s.Require().NotNil(user2)
					s.Equal("update_single_avatar2", user2.Avatar)
					user3, err := query.Query[User]().Find(users[1].ID)
					s.Nil(err)
					s.Require().NotNil(user3)
					s.Equal("update_single_avatar2", user3.Avatar)
				},
			},
			{
				name: "update columns by map, success",
				setup: func() {
					users := []User{{Name: "update_map_name", Avatar: "update_map_avatar"}, {Name: "update_map_name", Avatar: "update_map_avatar1"}}
					s.Nil(query.Query[User]().CreateMany(users))
					s.True(users[0].ID > 0)
					s.True(users[1].ID > 0)

					res, err := query.Query[User]().Where("name", "update_map_name").Update(map[string]any{
						"avatar": "update_map_avatar2",
					})
					s.Equal(int64(2), res.RowsAffected)
					s.Nil(err)

					user2, err := query.Query[User]().Find(users[0].ID)
					s.Nil(err)
					s.Require().NotNil(user2)
					s.Equal("update_map_avatar2", user2.Avatar)
					user3, err := query.Query[User]().Find(users[0].ID)
					s.Nil(err)
					s.Require().NotNil(user3)
					s.Equal("update_map_avatar2", user3.Avatar)
				},
			},
			{
				name: "update columns by model, success",
				setup: func() {
					users := []User{{Name: "update_model_name", Avatar: "update_model_avatar"}, {Name: "update_model_name", Avatar: "update_model_avatar1"}}
					s.Nil(query.Query[User]().CreateMany(users))
					s.True(users[0].ID > 0)
					s.True(users[1].ID > 0)

					res, err := query.Query[User]().Where("name", "update_model_name").Update(User{Avatar: "update_model_avatar2"})
					s.Equal(int64(2), res.RowsAffected)
					s.Nil(err)

					user2, err := query.Query[User]().Find(users[0].ID)
					s.Nil(err)
					s.Require().NotNil(user2)
					s.Equal("update_model_avatar2", user2.Avatar)
					user3, err := query.Query[User]().Find(users[0].ID)
					s.Nil(err)
					s.Require().NotNil(user3)
					s.Equal("update_model_avatar2", user3.Avatar)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

func (s *QueryTestSuite) TestUpdateOrCreate() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user, err := query.Query[User]().UpdateOrCreate(User{Name: "update_or_create_user"}, User{Avatar: "update_or_create_avatar"})
			s.Nil(err)
			s.Require().NotNil(user)
			s.True(user.ID > 0)

			user1, err := query.Query[User]().Where("name", "update_or_create_user").Find()
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user1.ID > 0)

			user2, err := query.Query[User]().UpdateOrCreate(User{Name: "update_or_create_user"}, User{Avatar: "update_or_create_avatar1"})
			s.Nil(err)
			s.Require().NotNil(user2)
			s.True(user2.ID > 0)
			s.Equal("update_or_create_avatar1", user2.Avatar)

			user3, err := query.Query[User]().Where("avatar", "update_or_create_avatar1").Find()
			s.Nil(err)
			s.Require().NotNil(user3)
			s.True(user3.ID > 0)

			count, err := query.Query[User]().Where("name", "update_or_create_user").Count()
			s.Nil(err)
			s.Equal(int64(1), count)
		})
	}
}

func (s *QueryTestSuite) TestWhen() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			users := []User{{Name: "when_user", Avatar: "when_avatar"}, {Name: "when_user", Avatar: "when_avatar1"}}
			s.Nil(query.Query[User]().CreateMany(users))
			s.True(users[0].ID > 0)
			s.True(users[1].ID > 0)

			s.Run("condition is true", func() {
				result, err := query.Query[User]().Where("name", "when_user").When(true, func(query contractsorm.Query[User]) contractsorm.Query[User] {
					return query.Where("avatar", "when_avatar")
				}).Get()
				s.Nil(err)
				s.Require().Equal(1, len(result))
				s.Equal("when_avatar", result[0].Avatar)
			})

			s.Run("condition is false", func() {
				result, err := query.Query[User]().Where("name", "when_user").When(false, func(query contractsorm.Query[User]) contractsorm.Query[User] {
					return query.Where("avatar", "when_avatar")
				}).Get()
				s.Nil(err)
				s.Equal(2, len(result))
			})

			s.Run("condition is false with false callback", func() {
				result, err := query.Query[User]().Where("name", "when_user").When(false, func(query contractsorm.Query[User]) contractsorm.Query[User] {
					return query.Where("avatar", "when_avatar")
				}, func(query contractsorm.Query[User]) contractsorm.Query[User] {
					return query.Where("avatar", "when_avatar1")
				}).Get()
				s.Nil(err)
				s.Require().Equal(1, len(result))
				s.Equal("when_avatar1", result[0].Avatar)
			})
		})
	}
}

func (s *QueryTestSuite) TestWhere() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "where_user", Avatar: "where_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_user1", Avatar: "where_avatar1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2, err := query.Query[User]().Where("name", "where_user").OrWhere("avatar", "where_avatar1").Get()
			s.Nil(err)
			s.Equal(2, len(user2))

			user3, err := query.Query[User]().Where("name", "where_user").Find()
			s.Nil(err)
			s.Require().NotNil(user3)
			s.True(user3.ID > 0)

			user4, err := query.Query[User]().Where("name", "where_user").Find()
			s.Nil(err)
			s.Require().NotNil(user4)
			s.True(user4.ID > 0)

			user5, err := query.Query[User]().Where(func(query contractsorm.Query[User]) contractsorm.Query[User] {
				return query.Where("name", "where_user").OrWhere("name", "where_user1")
			}).Where("avatar", "where_avatar").Find()
			s.Nil(err)
			s.Require().NotNil(user5)
			s.True(user5.ID > 0)
		})
	}
}

func (s *QueryTestSuite) TestWhereIn() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "where_in_user", Avatar: "where_in_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_in_user_1", Avatar: "where_in_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			users, err := query.Query[User]().WhereIn("id", []any{user.ID, user1.ID}).Get()
			s.Nil(err)
			s.True(len(users) == 2)
		})
	}
}

func (s *QueryTestSuite) TestOrWhereIn() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "where_in_user", Avatar: "where_in_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_in_user_1", Avatar: "where_in_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			users, err := query.Query[User]().Where("id", -1).OrWhereIn("id", []any{user.ID, user1.ID}).Get()
			s.Nil(err)
			s.True(len(users) == 2)
		})
	}
}

func (s *QueryTestSuite) TestWhereNotIn() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "where_in_user", Avatar: "where_in_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_in_user_1", Avatar: "where_in_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "where_in_user_2", Avatar: "where_in_avatar_2"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			user3, err := query.Query[User]().Where("id", user2.ID).WhereNotIn("id", []any{user.ID, user1.ID}).First()
			s.Nil(err)
			s.Require().NotNil(user3)
			s.True(user3.ID == user2.ID)
		})
	}
}

func (s *QueryTestSuite) TestOrWhereNotIn() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "where_in_user", Avatar: "where_in_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_in_user_1", Avatar: "where_in_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "where_in_user_2", Avatar: "where_in_avatar_2"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			users, err := query.Query[User]().Where("id", -1).OrWhereNotIn("id", []any{user.ID, user1.ID}).Get()
			s.Nil(err)
			var user2Found bool
			for _, user := range users {
				if user.ID == user2.ID {
					user2Found = true
				}
			}
			s.True(user2Found)
		})
	}
}

func (s *QueryTestSuite) TestWhereBetween() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			now := carbon.Now()

			user := User{Name: "where_between_user", Avatar: "where_between_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_between_user_1", Avatar: "where_between_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "where_between_user_2", Avatar: "where_between_avatar_2"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			users, err := query.Query[User]().WhereBetween("id", user.ID, user2.ID).Get()
			s.Nil(err)
			s.True(len(users) == 3)

			users1, err := query.Query[User]().WhereBetween("created_at", now.Copy().SubDay(), now.AddDay()).Get()
			s.Nil(err)
			s.True(len(users1) == 3)
		})
	}
}

func (s *QueryTestSuite) TestWhereNotBetween() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "where_not_between_user", Avatar: "where_not_between_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_not_between_user", Avatar: "where_not_between_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "where_not_between_user", Avatar: "where_not_between_avatar_2"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			now := carbon.Now().AddSecond()
			time.Sleep(2 * time.Second)

			user3 := User{Name: "where_not_between_user", Avatar: "where_not_between_avatar_2"}
			s.Nil(query.Query[User]().Create(&user3))
			s.True(user3.ID > 0)

			users, err := query.Query[User]().Where("name", "where_not_between_user").WhereNotBetween("id", user.ID, user2.ID).Get()
			s.Nil(err)
			s.Require().True(len(users) == 1)
			s.True(users[0].ID == user3.ID)

			users1, err := query.Query[User]().Where("name", "where_not_between_user").WhereNotBetween("created_at", now.Copy().SubDay(), now).Get()
			s.Nil(err)
			s.Require().True(len(users1) == 1)
			s.True(users1[0].ID == user3.ID)
		})
	}
}

func (s *QueryTestSuite) TestOrWhereBetween() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "or_where_between_user", Avatar: "or_where_between_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "or_where_between_user_1", Avatar: "or_where_between_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "or_where_between_user_2", Avatar: "or_where_between_avatar_2"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			now := carbon.Now().AddSecond()
			time.Sleep(2 * time.Second)

			user3 := User{Name: "or_where_between_user_3", Avatar: "or_where_between_avatar_3"}
			s.Nil(query.Query[User]().Create(&user3))
			s.True(user3.ID > 0)

			users, err := query.Query[User]().Where("name", "or_where_between_user_3").OrWhereBetween("id", user.ID, user2.ID).Get()
			s.Nil(err)
			s.True(len(users) == 4)

			users1, err := query.Query[User]().Where("name", "or_where_between_user_3").OrWhereBetween("created_at", now.Copy().SubDay(), now).Get()
			s.Nil(err)
			s.True(len(users1) == 4)
		})
	}
}

func (s *QueryTestSuite) TestOrWhereNotBetween() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "or_where_between_user", Avatar: "or_where_between_avatar"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "or_where_between_user_1", Avatar: "or_where_between_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			user2 := User{Name: "or_where_between_user_2", Avatar: "or_where_between_avatar_2"}
			s.Nil(query.Query[User]().Create(&user2))
			s.True(user2.ID > 0)

			now := carbon.Now().AddSecond()
			time.Sleep(2 * time.Second)

			user3 := User{Name: "or_where_between_user_3", Avatar: "or_where_between_avatar_3"}
			s.Nil(query.Query[User]().Create(&user3))
			s.True(user3.ID > 0)

			users, err := query.Query[User]().Where("name", "or_where_between_user_3").OrWhereNotBetween("id", user.ID, user2.ID).Get()
			s.Nil(err)
			s.True(len(users) == 1)

			users1, err := query.Query[User]().Where("name", "or_where_between_user_3").OrWhereNotBetween("created_at", now.Copy().SubDay(), now).Get()
			s.Nil(err)
			s.True(len(users1) == 1)
		})
	}
}

func (s *QueryTestSuite) TestWhereNull() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			bio := "where_null_bio"
			user := User{Name: "where_null_user", Avatar: "where_null_avatar", Bio: &bio}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_null_user", Avatar: "where_null_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			users, err := query.Query[User]().Where("name", "where_null_user").WhereNull("bio").Get()
			s.Nil(err)
			s.Require().True(len(users) == 1)
			s.True(users[0].ID == user1.ID)
		})
	}
}

func (s *QueryTestSuite) TestOrWhereNull() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			bio := "or_where_null_bio"
			user := User{Name: "or_where_null_user", Avatar: "or_where_null_avatar", Bio: &bio}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "or_where_null_user_1", Avatar: "or_where_null_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			users, err := query.Query[User]().Where("name", "or_where_null_user").OrWhereNull("bio").Get()
			s.Nil(err)
			s.True(len(users) >= 2)
		})
	}
}

func (s *QueryTestSuite) TestWhereNotNull() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			bio := "where_not_null_bio"
			user := User{Name: "where_not_null_user", Avatar: "where_not_null_avatar", Bio: &bio}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)

			user1 := User{Name: "where_not_null_user", Avatar: "where_not_null_avatar_1"}
			s.Nil(query.Query[User]().Create(&user1))
			s.True(user1.ID > 0)

			users, err := query.Query[User]().Where("name", "where_not_null_user").WhereNotNull("bio").Get()
			s.Nil(err)
			s.Require().True(len(users) == 1)
			s.True(users[0].ID == user.ID)
		})
	}
}

func (s *QueryTestSuite) TestWithoutEvents() {
	for _, query := range s.queries {
		tests := []struct {
			name  string
			setup func()
		}{
			{
				name: "success",
				setup: func() {
					user := User{Name: "event_save_without_name", Avatar: "without_events_avatar"}
					s.Nil(query.Query[User]().WithoutEvents().Save(&user))
					s.True(user.ID > 0)
					s.Equal("without_events_avatar", user.Avatar)

					user1, err := query.Query[User]().Find(user.ID)
					s.Nil(err)
					s.Require().NotNil(user1)
					s.Equal("event_save_without_name", user1.Name)
					s.Equal("without_events_avatar", user1.Avatar)
				},
			},
		}
		for _, test := range tests {
			s.Run(test.name, func() {
				test.setup()
			})
		}
	}
}

// TestRemovedScopes pins the removal API against the scopes a query carries: the "*"-style call
// drops every one of them, a named call drops exactly its own — the builder-local form of the shape
// the model-declared version pinned.
func (s *QueryTestSuite) TestRemovedScopes() {
	prepareData := func(query *TestQuery) {
		globalScope := GlobalScope{Name: "name_scope", Avatar: "avatar_scope"}
		s.Nil(query.Query[GlobalScope]().Create(&globalScope))
		s.True(globalScope.ID > 0)

		globalScope1 := GlobalScope{Name: "name_scope", Avatar: "avatar_scope1"}
		s.Nil(query.Query[GlobalScope]().Create(&globalScope1))
		s.True(globalScope1.ID > 0)
	}

	for driver, query := range s.queries {
		s.Run(driver, func() {
			query.CreateTable(TestTableGlobalScopes)
			prepareData(query)

			globalScopes, err := AppliedScopes(query.Query[GlobalScope]()).RemoveScope("avatar").RemoveScope("name").Get()
			s.Nil(err)
			s.Require().Len(globalScopes, 2)
			s.True(globalScopes[0].ID > 0)
			s.Equal("avatar_scope", globalScopes[0].Avatar)
			s.Equal("avatar_scope1", globalScopes[1].Avatar)

			globalScopes, err = AppliedScopes(query.Query[GlobalScope]()).RemoveScope("name").Get()
			s.Nil(err)
			s.Require().Len(globalScopes, 1)
			s.True(globalScopes[0].ID > 0)
			s.Equal("avatar_scope", globalScopes[0].Avatar)
		})
	}
}

func (s *QueryTestSuite) TestWith() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "with_user"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)
			addr := &Address{Name: "with_address"}
			s.Nil(query.Tx().HasOne[Address](&user, "Address").Save(addr))
			user.Address = addr
			books := []Book{{Name: "with_book0"}, {Name: "with_book1"}}
			s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
			user.Books = []*Book{&books[0], &books[1]}
			s.True(user.ID > 0)
			s.True(user.Address.ID > 0)
			s.True(user.Books[0].ID > 0)
			s.True(user.Books[1].ID > 0)

			tests := []struct {
				description string
				setup       func(description string)
			}{
				{
					description: "simple",
					setup: func(description string) {
						user1, err := query.Query[User]().With("Address").With("Books").Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(user1)
						s.True(user1.ID > 0)
						s.True(user1.Address.ID > 0)
						s.True(user1.Books[0].ID > 0)
						s.True(user1.Books[1].ID > 0)
					},
				},
				{
					description: "with simple conditions",
					setup: func(description string) {
						user1, err := query.Query[User]().WithRel[Book]("Books", func(query contractsorm.Query[Book]) contractsorm.Query[Book] {
							return query.Where("name", "with_book0")
						}).Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(user1)
						s.True(user1.ID > 0)
						s.Nil(user1.Address)
						s.Require().Equal(1, len(user1.Books))
						s.Equal("with_book0", user1.Books[0].Name)
					},
				},
				{
					description: "with func conditions",
					setup: func(description string) {
						user1, err := query.Query[User]().WithRel[Book]("Books", func(query contractsorm.Query[Book]) contractsorm.Query[Book] {
							return query.Where("name", "with_book0").Select("id", "user_id", "name")
						}).Find(user.ID)
						s.Nil(err)
						s.Require().NotNil(user1)
						s.True(user1.ID > 0)
						s.Nil(user1.Address)
						s.Require().Equal(1, len(user1.Books))
						s.Equal("with_book0", user1.Books[0].Name)
					},
				},
			}
			for _, test := range tests {
				test.setup(test.description)
			}
		})
	}
}

func (s *QueryTestSuite) TestWithNesting() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := User{Name: "with_nesting_user"}
			s.Nil(query.Query[User]().Create(&user))
			s.True(user.ID > 0)
			book0 := &Book{Name: "with_nesting_book0"}
			s.Nil(query.Query[Book]().Create(book0))
			author0 := &Author{Name: "with_nesting_author0"}
			s.Nil(query.Tx().HasOne[Author](book0, "Author").Save(author0))
			book0.Author = author0
			book1 := &Book{Name: "with_nesting_book1"}
			s.Nil(query.Query[Book]().Create(book1))
			author1 := &Author{Name: "with_nesting_author1"}
			s.Nil(query.Tx().HasOne[Author](book1, "Author").Save(author1))
			book1.Author = author1
			books := []Book{*book0, *book1}
			s.Nil(query.Tx().HasMany[Book](&user, "Books").SaveMany(books))
			user.Books = []*Book{&books[0], &books[1]}
			s.True(user.Books[0].ID > 0)
			s.True(user.Books[0].Author.ID > 0)
			s.True(user.Books[1].ID > 0)
			s.True(user.Books[1].Author.ID > 0)

			user1, err := query.Query[User]().With("Books.Author").Find(user.ID)
			s.Nil(err)
			s.Require().NotNil(user1)
			s.True(user1.ID > 0)
			s.Equal("with_nesting_user", user1.Name)
			s.True(user1.Books[0].ID > 0)
			s.Equal("with_nesting_book0", user1.Books[0].Name)
			s.True(user1.Books[0].Author.ID > 0)
			s.Equal("with_nesting_author0", user1.Books[0].Author.Name)
			s.True(user1.Books[1].ID > 0)
			s.Equal("with_nesting_book1", user1.Books[1].Name)
			s.True(user1.Books[1].Author.ID > 0)
			s.Equal("with_nesting_author1", user1.Books[1].Author.Name)
		})
	}
}

func (s *QueryTestSuite) TestJsonWhereClauses() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			data := []JsonData{
				{
					Data: `{"string":"first","int":123,"float":123.456,"bool":true,"array":["abc","def","ghi"],"nested":{"string":"first","int":456},"objects":[{"level":"first","value":"abc"},{"level":"second","value":"def"}]}`,
				},
				{
					Data: `{"string":"second","int":123,"float":789.123,"bool":false,"array":["jkl","def","abc"]}`,
				},
			}
			s.Nil(query.Query[JsonData]().CreateMany(data))

			tests := []struct {
				name   string
				find   func(...any) ([]JsonData, error)
				assert func([]JsonData)
			}{
				{
					name: "string key",
					find: query.Query[JsonData]().Where("data->string", "first").Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 1)
						s.JSONEq(data[0].Data, items[0].Data)
					},
				},
				{
					name: "int key",
					find: query.Query[JsonData]().Where("data->int", 123).Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 2)
						s.JSONEq(data[0].Data, items[0].Data)
						s.JSONEq(data[1].Data, items[1].Data)
					},
				},
				{
					name: "float key(multiple values)",
					find: query.Query[JsonData]().WhereIn("data->float", []any{123.456, 789.123}).Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 2)
						s.JSONEq(data[0].Data, items[0].Data)
						s.JSONEq(data[1].Data, items[1].Data)
					},
				},
				{
					name: "bool key(pointer)",
					find: query.Query[JsonData]().Where("data->bool", new(false)).Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 1)
						s.JSONEq(data[1].Data, items[0].Data)
					},
				},
				{
					name: "nested key",
					find: query.Query[JsonData]().Where("data->nested->int", 456).Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 1)
						s.JSONEq(data[0].Data, items[0].Data)
					},
				},
				{
					name: "nested key with array",
					find: query.Query[JsonData]().Where("data->objects[0]->level", "first").Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 1)
						s.JSONEq(data[0].Data, items[0].Data)
					},
				},
				{
					name: "key exists",
					find: query.Query[JsonData]().WhereJsonContainsKey("data->nested->string").Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 1)
						s.JSONEq(data[0].Data, items[0].Data)
					},
				},
				{
					name: "key does not exist",
					find: query.Query[JsonData]().WhereJsonDoesntContainKey("data->nested->string").Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 1)
						s.JSONEq(data[1].Data, items[0].Data)
					},
				},
				{
					name: "array contains",
					find: query.Query[JsonData]().WhereJsonContains("data->array", "abc").Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 2)
						s.JSONEq(data[0].Data, items[0].Data)
						s.JSONEq(data[1].Data, items[1].Data)
					},
				},
				{
					name: "array does not contain",
					find: query.Query[JsonData]().WhereJsonDoesntContain("data->array", "abc").Get,
					assert: func(items []JsonData) {
						s.Len(items, 0)
					},
				},
				{
					name: "array contains multiple values",
					find: query.Query[JsonData]().WhereJsonContains("data->array", []string{"abc", "def"}).Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 2)
						s.JSONEq(data[0].Data, items[0].Data)
						s.JSONEq(data[1].Data, items[1].Data)
					},
				},
				{
					name: "array length",
					find: query.Query[JsonData]().WhereJsonLength("data->array", 2).Get,
					assert: func(items []JsonData) {
						s.Len(items, 0)
					},
				},
				{
					name: "array length greater than",
					find: query.Query[JsonData]().WhereJsonLength("data->array", ">", 2).Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 2)
						s.JSONEq(data[0].Data, items[0].Data)
						s.JSONEq(data[1].Data, items[1].Data)
					},
				},
				{
					name: "string or float key",
					find: query.Query[JsonData]().Where("data->string", "first").OrWhere("data->float", 789.123).Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 2)
						s.JSONEq(data[0].Data, items[0].Data)
						s.JSONEq(data[1].Data, items[1].Data)
					},
				},
				{
					name: "contains or key does not exist",
					find: query.Query[JsonData]().WhereJsonContains("data->array", "ghi").OrWhereJsonDoesntContainKey("data->nested->string").Get,
					assert: func(items []JsonData) {
						s.Require().Len(items, 2)
						s.JSONEq(data[0].Data, items[0].Data)
						s.JSONEq(data[1].Data, items[1].Data)
					},
				},
			}

			for _, tt := range tests {
				s.Run(tt.name, func() {
					items, err := tt.find()
					s.NoError(err)
					tt.assert(items)
				})
			}
		})
	}
}

func (s *QueryTestSuite) TestJsonColumnsUpdate() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			data := []JsonData{
				{
					Data: `{"string":"first","int":123,"float":123.456,"bool":true,"array":["abc","def","ghi"],"nested":{"string":"first","int":456},"objects":[{"level":"first","value":"abc"},{"level":"second","value":"def"}]}`,
				},
			}
			s.NoError(query.Query[JsonData]().CreateMany(data))

			tests := []struct {
				name   string
				update map[string]any
				assert func(before JsonData, after JsonData)
			}{
				{
					name:   "update string",
					update: map[string]any{"data->string": "updated_first"},
					assert: func(before JsonData, after JsonData) {
						s.NotContains(before.Data, "updated_first")
						s.Contains(after.Data, "updated_first")
					},
				},
				{
					name:   "update int",
					update: map[string]any{"data->int": 789},
					assert: func(before JsonData, after JsonData) {
						s.NotContains(before.Data, "789")
						s.Contains(after.Data, "789")
					},
				},
				{
					name:   "update float(pointer)",
					update: map[string]any{"data->float": new(456.789)},
					assert: func(before JsonData, after JsonData) {
						// SQL Server may render a float using exponent notation. Check
						// the JSON number, not its equivalent textual spelling.
						var oldValue, newValue map[string]any
						s.Require().NoError(json.Unmarshal([]byte(before.Data), &oldValue))
						s.Require().NoError(json.Unmarshal([]byte(after.Data), &newValue))
						s.NotEqual(456.789, oldValue["float"])
						s.Equal(456.789, newValue["float"])
					},
				},
				{
					name:   "update array",
					update: map[string]any{"data->array": []string{"uvw", "xyz"}},
					assert: func(before JsonData, after JsonData) {
						s.NotContains(before.Data, "uvw")
						s.Contains(after.Data, "uvw")

						s.NotContains(before.Data, "xyz")
						s.Contains(after.Data, "xyz")
					},
				},
				{
					name: "update multiple keys",
					update: map[string]any{
						"data->bool":              false,
						"data->objects[0]->level": "first_changed",
						"data->nested->string":    "updated_nested_string",
					},
					assert: func(before JsonData, after JsonData) {
						s.NotContains(before.Data, "false")
						s.Contains(after.Data, "false")

						s.NotContains(before.Data, "first_changed")
						s.Contains(after.Data, "first_changed")

						s.NotContains(before.Data, "updated_nested_string")
						s.Contains(after.Data, "updated_nested_string")

					},
				},
			}

			for _, tt := range tests {
				s.Run(tt.name, func() {
					before, err := query.Query[JsonData]().First()
					s.NoError(err)
					s.Require().NotNil(before)
					res, err := query.Query[JsonData]().Model(before).Update(tt.update)
					s.NoError(err)
					s.Equal(int64(1), res.RowsAffected)
					after, err := query.Query[JsonData]().Where("id", before.ID).First()
					s.NoError(err)
					s.Require().NotNil(after)
					s.NotEqual(before.Data, after.Data)
					tt.assert(*before, *after)
				})
			}
		})
	}
}

func TestCustomConnection(t *testing.T) {
	postgresTestQuery := NewTestQueryBuilder().Postgres("", false)
	postgresTestQuery.CreateTable()

	sqliteTestQuery := NewTestQueryBuilder().Sqlite("", false)
	sqliteTestQuery.CreateTable()

	// Each statement starts a new chain from the connection, as Laravel's Model::query() does.
	// Holding one handle would accumulate clauses, because a fluent call writes to its receiver.
	review := Review{Body: "create_review"}
	assert.Nil(t, postgresTestQuery.Query[Review]().Create(&review))
	assert.True(t, review.ID > 0)

	review1, err := postgresTestQuery.Query[Review]().Where("body", "create_review").First()
	assert.Nil(t, err)
	if assert.NotNil(t, review1) {
		assert.True(t, review1.ID > 0)
	}

	config := sqliteTestQuery.Driver().Pool().Writers[0]
	config.Connection = "sqlite"
	mockDatabaseConfig(postgresTestQuery.MockConfig(), config)

	product := Product{Name: "create_product"}
	assert.Nil(t, postgresTestQuery.Query[Product]().Create(&product))
	assert.True(t, product.ID > 0)

	product1, err := postgresTestQuery.Query[Product]().Where("name", "create_product").First()
	assert.Nil(t, err)
	if assert.NotNil(t, product1) {
		assert.True(t, product1.ID > 0)
	}

	product2, err := postgresTestQuery.Query[Product]().Where("name", "create_product1").First()
	assert.Nil(t, err)
	assert.Nil(t, product2)

	config = postgresTestQuery.Driver().Pool().Writers[0]
	config.Connection = "dummy"
	mockDatabaseConfig(postgresTestQuery.MockConfig(), config)

	person := Person{Name: "create_person"}
	assert.NotNil(t, postgresTestQuery.Query[Person]().Create(&person))
	assert.True(t, person.ID == 0)

	docker, err := sqliteTestQuery.Driver().Docker()
	assert.NoError(t, err)
	assert.NoError(t, docker.Shutdown())
}

func TestOrmReadWriteSeparate(t *testing.T) {
	dbs := NewTestQueryBuilder().AllWithReadWrite()

	for drive, db := range dbs {
		t.Run(drive, func(t *testing.T) {
			db["read"].CreateTable(TestTableUsers)
			db["write"].CreateTable(TestTableUsers)

			user1 := User{Name: "user"}
			assert.Nil(t, db["mix"].Query[User]().Create(&user1))
			assert.True(t, user1.ID > 0)

			user2, err := db["mix"].Query[User]().Find(user1.ID)
			assert.Nil(t, err)
			assert.Nil(t, user2)

			user3, err := db["read"].Query[User]().Find(user1.ID)
			assert.Nil(t, err)
			assert.Nil(t, user3)

			user4, err := db["write"].Query[User]().Find(user1.ID)
			assert.Nil(t, err)
			if assert.NotNil(t, user4) {
				assert.True(t, user4.ID > 0)
			}
		})
	}

	docker, err := dbs[sqlite.Name]["read"].Driver().Docker()
	assert.NoError(t, err)
	assert.NoError(t, docker.Shutdown())

	docker, err = dbs[sqlite.Name]["write"].Driver().Docker()
	assert.NoError(t, err)
	assert.NoError(t, docker.Shutdown())
}

// A model names its own table through TableName(): User declares "users", and the connection
// prefix is applied to that declared name by the grammar, so the model reads and writes
// "goravel_users". The connection's `singular` setting is only consulted for a model that
// declares no table, so passing singular=true here is inert - a declared name is authoritative
// and the config cannot singularise it.
func TestTablePrefixAndDeclaredTableName(t *testing.T) {
	queries := NewTestQueryBuilder().All("goravel_", true)

	for drive, query := range queries {
		t.Run(drive, func(t *testing.T) {
			// The table the model resolves to: declared "users" plus the "goravel_" prefix.
			query.CreateTable(TestTableUsers)

			user := User{Name: "user"}
			assert.Nil(t, query.Query[User]().Create(&user))
			assert.True(t, user.ID > 0)

			user1, err := query.Query[User]().Find(user.ID)
			assert.Nil(t, err)
			if assert.NotNil(t, user1) {
				assert.True(t, user1.ID > 0)
			}
		})
	}

	if queries[sqlite.Name] != nil {
		docker, err := queries[sqlite.Name].Driver().Docker()
		assert.NoError(t, err)
		assert.NoError(t, docker.Shutdown())
	}
}

func TestPostgresWithSchema(t *testing.T) {
	postgresTestQuery := NewTestQueryBuilder().Postgres("", false)
	postgresTestQuery.WithSchema(testSchema)
	postgresTestQuery.CreateTable(TestTableUsers)

	user := User{Name: "first_user"}
	assert.Nil(t, postgresTestQuery.Query[User]().Create(&user))
	assert.True(t, user.ID > 0)

	user1, err := postgresTestQuery.Query[User]().Where("name", "first_user").First()
	assert.Nil(t, err)
	if assert.NotNil(t, user1) {
		assert.True(t, user1.ID > 0)
	}
}

func TestSqlserverWithSchema(t *testing.T) {
	sqlserverTestQuery := NewTestQueryBuilder().Sqlserver("", false)
	sqlserverTestQuery.WithSchema(testSchema)
	sqlserverTestQuery.CreateTable(TestTableSchema)

	schema := Schema{Name: "first_schema"}
	assert.Nil(t, sqlserverTestQuery.Query[Schema]().Create(&schema))
	assert.True(t, schema.ID > 0)

	schema1, err := sqlserverTestQuery.Query[Schema]().Where("name", "first_schema").First()
	assert.Nil(t, err)
	if assert.NotNil(t, schema1) {
		assert.True(t, schema1.ID > 0)
	}
}

// https://github.com/goravel/goravel/issues/706
func TestTimezone(t *testing.T) {
	queries := NewTestQueryBuilder().AllWithTimezone("Asia/Shanghai")

	defer func() {
		if queries[sqlite.Name] != nil {
			docker, err := queries[sqlite.Name].Driver().Docker()
			assert.NoError(t, err)
			assert.NoError(t, docker.Shutdown())
		}
	}()

	for driver, query := range queries {
		t.Run(driver, func(t *testing.T) {
			query.CreateTable()

			user := User{Name: "count_user", Avatar: "count_avatar"}
			assert.Nil(t, query.Query[User]().Create(&user))
			assert.True(t, user.ID > 0)

			user1 := User{Name: "count_user", Avatar: "count_avatar1"}
			assert.Nil(t, query.Query[User]().Create(&user1))
			assert.True(t, user1.ID > 0)

			count, err := query.Query[User]().Where("name", "count_user").Count()
			assert.Nil(t, err)
			assert.True(t, count > 0)

			count, err = query.EngineQuery().Table("users").Where("name", "count_user").Count()
			assert.Nil(t, err)
			assert.True(t, count > 0)
		})
	}
}

func paginator[T any](page string, limit string) func(methods contractsorm.Query[T]) contractsorm.Query[T] {
	return func(query contractsorm.Query[T]) contractsorm.Query[T] {
		page, _ := strconv.Atoi(page)
		limit, _ := strconv.Atoi(limit)
		offset := (page - 1) * limit

		return query.Offset(offset).Limit(limit)
	}
}

func (s *QueryTestSuite) TestUuidColumn() {
	for driver, query := range s.queries {
		s.Run(fmt.Sprintf("TestUuidColumn_%s", driver), func() {
			id, _ := uuid.NewV7()
			// Test UUID column creation and operations
			entity := UuidEntity{
				Uuid: id.String(),
				Name: "test_uuid_entity",
			}

			err := query.Query[UuidEntity]().Create(&entity)
			s.NoError(err)
			s.NotEmpty(entity.Uuid)

			// Test finding by UUID
			foundEntity, err := query.Query[UuidEntity]().Where("uuid", entity.Uuid).First()
			s.NoError(err)
			s.Require().NotNil(foundEntity)
			s.Equal("test_uuid_entity", foundEntity.Name)

			// Test UUID format (basic validation)
			s.Len(entity.Uuid, 36) // Standard UUID length with hyphens
			s.Contains(entity.Uuid, "-")
		})
	}
}

func (s *QueryTestSuite) TestUlidColumn() {
	for driver, query := range s.queries {
		s.Run(fmt.Sprintf("TestUlidColumn_%s", driver), func() {
			// Test ULID column creation and operations
			entity := UlidEntity{
				ID:   "01AN4Z07BY79KA1307SR9X4MV3", // Valid ULID
				Name: "test_ulid_entity",
			}

			err := query.Query[UlidEntity]().Create(&entity)
			s.NoError(err)
			s.NotEmpty(entity.ID)

			// Test finding by ULID
			foundEntity, err := query.Query[UlidEntity]().Where("id", entity.ID).First()
			s.NoError(err)
			s.Require().NotNil(foundEntity)
			s.Equal("test_ulid_entity", foundEntity.Name)
			s.Equal(entity.ID, foundEntity.ID)

			// Test ULID format (basic validation)
			s.Len(entity.ID, 26) // Standard ULID length
		})
	}
}

func (s *QueryTestSuite) TestMorphableRelationships() {
	for driver, query := range s.queries {
		s.Run(fmt.Sprintf("TestMorphableRelationships_%s", driver), func() {
			user := User{
				Name: "test_user",
			}

			err := query.Query[User]().Create(&user)
			s.NoError(err)

			entity := House{
				Name:          "test_morph_house",
				HouseableID:   user.ID,
				HouseableType: "users",
			}

			err = query.Query[House]().Create(&entity)
			s.NoError(err)

			// Test finding by morph type
			foundEntity, err := query.Query[House]().Where("houseable_type", "users").First()
			s.NoError(err)
			s.Require().NotNil(foundEntity)
			s.Equal("test_morph_house", foundEntity.Name)
			s.Equal(uint(1), foundEntity.HouseableID)
			s.Equal("users", foundEntity.HouseableType)

			// Test finding by morph type
			userWithHouse, err := query.Query[User]().Where("id", user.ID).With("House").First()
			s.NoError(err)
			s.Require().NotNil(userWithHouse)

			s.Equal("test_user", userWithHouse.Name)
			s.NotNil(userWithHouse.House)
			s.Equal("test_morph_house", userWithHouse.House.Name)
			s.Equal(uint(1), userWithHouse.House.HouseableID)
		})
	}
}

func (s *QueryTestSuite) TestUuidMorphableRelationships() {
	for driver, query := range s.queries {
		s.Run(fmt.Sprintf("TestUuidMorphableRelationships_%s", driver), func() {
			// Test UUID morph relationships
			entity := UuidMorphableEntity{
				Name:          "test_uuid_morph_entity",
				MorphableID:   "550e8400-e29b-41d4-a716-446655440000",
				MorphableType: "User",
			}

			err := query.Query[UuidMorphableEntity]().Create(&entity)
			s.NoError(err)
			s.True(entity.ID > 0)

			// Test finding by UUID morph
			foundEntity, err := query.Query[UuidMorphableEntity]().Where("morphable_id", "550e8400-e29b-41d4-a716-446655440000").First()
			s.NoError(err)
			s.Require().NotNil(foundEntity)
			s.Equal("test_uuid_morph_entity", foundEntity.Name)
			s.Equal("User", foundEntity.MorphableType)

			// SQL Server stores UUIDs as binary data, so we need to handle this differently
			if driver == "SQL Server" {
				// For SQL Server, we need to verify the UUID is stored correctly
				// but the format may be different (binary vs string)
				s.NotEmpty(foundEntity.MorphableID)
				// We can't do exact string comparison for SQL Server UUID format
			} else {
				// For other databases, we can do string comparison
				s.Equal("550e8400-e29b-41d4-a716-446655440000", foundEntity.MorphableID)

				// Test UUID format validation
				s.Len(foundEntity.MorphableID, 36)
				s.Contains(foundEntity.MorphableID, "-")
			}
		})
	}
}

func (s *QueryTestSuite) TestUlidMorphableRelationships() {
	for driver, query := range s.queries {
		s.Run(fmt.Sprintf("TestUlidMorphableRelationships_%s", driver), func() {
			// Test ULID morph relationships
			entity := UlidMorphableEntity{
				Name:          "test_ulid_morph_entity",
				MorphableID:   "01AN4Z07BY79KA1307SR9X4MV3",
				MorphableType: "User",
			}

			err := query.Query[UlidMorphableEntity]().Create(&entity)
			s.NoError(err)
			s.True(entity.ID > 0)

			// Test finding by ULID morph
			foundEntity, err := query.Query[UlidMorphableEntity]().Where("morphable_id", "01AN4Z07BY79KA1307SR9X4MV3").First()
			s.NoError(err)
			s.Require().NotNil(foundEntity)
			s.Equal("test_ulid_morph_entity", foundEntity.Name)
			s.Equal("01AN4Z07BY79KA1307SR9X4MV3", foundEntity.MorphableID)
			s.Equal("User", foundEntity.MorphableType)

			// Test ULID format validation
			s.Len(foundEntity.MorphableID, 26)
		})
	}
}

func (s *QueryTestSuite) TestMorphablePolymorphicQueries() {
	for driver, query := range s.queries {
		s.Run(fmt.Sprintf("TestMorphablePolymorphicQueries_%s", driver), func() {
			// Create morph entities for different types
			entities := []MorphableEntity{
				{Name: "user_morph_1", MorphableID: 1, MorphableType: "User"},
				{Name: "user_morph_2", MorphableID: 2, MorphableType: "User"},
				{Name: "post_morph_1", MorphableID: 1, MorphableType: "Post"},
				{Name: "post_morph_2", MorphableID: 2, MorphableType: "Post"},
			}

			for _, entity := range entities {
				err := query.Query[MorphableEntity]().Create(&entity)
				s.NoError(err)
			}

			// Test querying by morph type
			userMorphs, err := query.Query[MorphableEntity]().Where("morphable_type", "User").Get()
			s.NoError(err)
			s.Len(userMorphs, 2)

			postMorphs, err := query.Query[MorphableEntity]().Where("morphable_type", "Post").Get()
			s.NoError(err)
			s.Len(postMorphs, 2)

			// Test querying by morph type and ID
			specificMorph, err := query.Query[MorphableEntity]().Where("morphable_type", "User").Where("morphable_id", 1).First()
			s.NoError(err)
			s.Require().NotNil(specificMorph)
			s.Equal("user_morph_1", specificMorph.Name)

			// Test combined queries
			combinedMorphs, err := query.Query[MorphableEntity]().Where("morphable_id", 1).Get()
			s.NoError(err)
			s.Len(combinedMorphs, 2) // Should find both User and Post with ID 1
		})
	}
}

func (s *QueryTestSuite) TestWhereAny() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			users := []User{
				{Name: "where_any_user1", Avatar: "where_any_avatar1", Bio: new("bio1")},
				{Name: "where_any_user2", Avatar: "where_any_avatar2", Bio: new("bio2")},
				{Name: "where_any_user3", Avatar: "where_any_avatar3", Bio: new("bio3")},
				{Name: "where_any_user4", Avatar: "where_any_avatar4", Bio: new("bio4")},
			}
			s.Nil(query.Query[User]().CreateMany(users))

			tests := []struct {
				name   string
				find   func(...any) ([]User, error)
				assert func([]User)
			}{
				{
					name: "equals operator with single match",
					find: query.Query[User]().WhereAny([]string{"name", "avatar"}, "=", "where_any_user1").Get,
					assert: func(items []User) {
						s.Require().Len(items, 1)
						s.Equal("where_any_user1", items[0].Name)
					},
				},
				{
					name: "equals operator with multiple matches",
					find: query.Query[User]().WhereAny([]string{"name", "avatar"}, "=", "where_any_avatar2").Get,
					assert: func(items []User) {
						s.Require().Len(items, 1)
						s.Equal("where_any_user2", items[0].Name)
					},
				},
				{
					name: "combined with Where clause - simple",
					find: query.Query[User]().Where("name", "where_any_user2").WhereAny([]string{"avatar"}, "=", "where_any_avatar2").Get,
					assert: func(items []User) {
						s.Require().Len(items, 1)
						s.Equal("where_any_user2", items[0].Name)
					},
				},
				{
					name: "Where before and after WhereAny",
					find: query.Query[User]().Where("name", "LIKE", "where_any%").WhereAny([]string{"avatar"}, "=", "where_any_avatar1").WhereNotNull("bio").Get,
					assert: func(items []User) {
						s.Require().Len(items, 1)
						s.Equal("where_any_user1", items[0].Name)
					},
				},
				{
					name: "no matches",
					find: query.Query[User]().WhereAny([]string{"name", "avatar"}, "=", "nonexistent").Get,
					assert: func(items []User) {
						s.Len(items, 0)
					},
				},
				{
					name: "multiple WhereAny calls",
					find: query.Query[User]().WhereAny([]string{"name"}, "IN", []string{"where_any_user1", "where_any_user2"}).WhereAny([]string{"avatar"}, "IN", []string{"where_any_avatar1", "where_any_avatar2"}).Get,
					assert: func(items []User) {
						s.Len(items, 2)
					},
				},
			}

			for _, tt := range tests {
				s.Run(tt.name, func() {
					items, err := tt.find()
					s.Nil(err)
					tt.assert(items)
				})
			}
		})
	}
}

func (s *QueryTestSuite) TestWhereAll() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			users := []User{
				{Name: "where_all_user1", Avatar: "where_all_avatar1", Bio: new("bio1")},
				{Name: "where_all_user1", Avatar: "where_all_avatar2", Bio: new("bio2")},
				{Name: "where_all_user2", Avatar: "where_all_avatar1", Bio: new("bio3")},
				{Name: "where_all_user2", Avatar: "where_all_avatar2", Bio: new("bio4")},
			}
			s.Nil(query.Query[User]().CreateMany(users))

			tests := []struct {
				name   string
				find   func(...any) ([]User, error)
				assert func([]User)
			}{
				{
					name: "equals operator - all columns match",
					find: query.Query[User]().WhereAll([]string{"name", "avatar"}, "=", "where_all_user1").Get,
					assert: func(items []User) {
						s.Len(items, 0)
					},
				},
				{
					name: "single column match",
					find: query.Query[User]().WhereAll([]string{"name"}, "=", "where_all_user1").Get,
					assert: func(items []User) {
						s.Require().Len(items, 2)
						s.Equal("where_all_user1", items[0].Name)
						s.Equal("where_all_user1", items[1].Name)
					},
				},
				{
					name: "combined with Where clause - simple",
					find: query.Query[User]().Where("name", "where_all_user2").WhereAll([]string{"avatar"}, "=", "where_all_avatar1").Get,
					assert: func(items []User) {
						s.Require().Len(items, 1)
						s.Equal("where_all_user2", items[0].Name)
						s.Equal("where_all_avatar1", items[0].Avatar)
					},
				},
				{
					name: "Where before and after WhereAll",
					find: query.Query[User]().Where("name", "LIKE", "where_all%").WhereAll([]string{"avatar"}, "=", "where_all_avatar1").WhereNotNull("bio").Get,
					assert: func(items []User) {
						s.Len(items, 2)
					},
				},
				{
					name: "no matches",
					find: query.Query[User]().WhereAll([]string{"name", "avatar"}, "=", "nonexistent").Get,
					assert: func(items []User) {
						s.Len(items, 0)
					},
				},
				{
					name: "multiple WhereAll calls",
					find: query.Query[User]().WhereAll([]string{"name"}, "=", "where_all_user1").WhereAll([]string{"avatar"}, "=", "where_all_avatar1").Get,
					assert: func(items []User) {
						s.Require().Len(items, 1)
						s.Equal("where_all_user1", items[0].Name)
						s.Equal("where_all_avatar1", items[0].Avatar)
					},
				},
			}

			for _, tt := range tests {
				s.Run(tt.name, func() {
					items, err := tt.find()
					s.Nil(err)
					tt.assert(items)
				})
			}
		})
	}
}

func (s *QueryTestSuite) TestWhereNone() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			users := []User{
				{Name: "where_none_user1", Avatar: "where_none_avatar1", Bio: new("bio1")},
				{Name: "where_none_user2", Avatar: "where_none_avatar2", Bio: new("bio2")},
				{Name: "where_none_user3", Avatar: "where_none_avatar3", Bio: new("bio3")},
				{Name: "where_none_user4", Avatar: "where_none_avatar4", Bio: new("bio4")},
			}
			s.Nil(query.Query[User]().CreateMany(users))

			tests := []struct {
				name   string
				find   func(...any) ([]User, error)
				assert func([]User)
			}{
				{
					name: "equals operator - exclude single value",
					find: query.Query[User]().WhereNone([]string{"name"}, "=", "where_none_user1").Get,
					assert: func(items []User) {
						s.Require().Len(items, 3)
						s.Equal("where_none_user2", items[0].Name)
						s.Equal("where_none_user3", items[1].Name)
						s.Equal("where_none_user4", items[2].Name)
					},
				},
				{
					name: "equals operator - exclude from multiple columns",
					find: query.Query[User]().WhereNone([]string{"name", "avatar"}, "=", "where_none_user1").Get,
					assert: func(items []User) {
						s.Len(items, 3)
					},
				},
				{
					name: "combined with Where clause - simple",
					find: query.Query[User]().Where("name", "LIKE", "where_none%").WhereNone([]string{"avatar"}, "=", "where_none_avatar1").Get,
					assert: func(items []User) {
						s.Require().Len(items, 3)
						s.Equal("where_none_user2", items[0].Name)
						s.Equal("where_none_user3", items[1].Name)
						s.Equal("where_none_user4", items[2].Name)
					},
				},
				{
					name: "Where before and after WhereNone",
					find: query.Query[User]().Where("name", "LIKE", "where_none%").WhereNone([]string{"avatar"}, "=", "where_none_avatar1").WhereNotNull("bio").Get,
					assert: func(items []User) {
						s.Len(items, 3)
					},
				},
				{
					name: "no matches - all excluded",
					find: query.Query[User]().WhereNone([]string{"name"}, "LIKE", "where_none%").Get,
					assert: func(items []User) {
						s.Len(items, 0)
					},
				},
				{
					name: "all records match when excluding non-existent value",
					find: query.Query[User]().WhereNone([]string{"name", "avatar"}, "=", "nonexistent").Get,
					assert: func(items []User) {
						s.Len(items, 4)
					},
				},
				{
					name: "multiple WhereNone calls",
					find: query.Query[User]().WhereNone([]string{"name"}, "=", "where_none_user1").WhereNone([]string{"avatar"}, "=", "where_none_avatar4").Get,
					assert: func(items []User) {
						s.Require().Len(items, 2)
						s.Equal("where_none_user2", items[0].Name)
						s.Equal("where_none_user3", items[1].Name)
					},
				},
			}

			for _, tt := range tests {
				s.Run(tt.name, func() {
					items, err := tt.find()
					s.Nil(err)
					tt.assert(items)
				})
			}
		})
	}
}

func Benchmark_Orm(b *testing.B) {
	query := NewTestQueryBuilder().Postgres("", false)
	query.CreateTable(TestTableAuthors)

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		author := Author{
			Name:   "benchmark",
			BookID: 1,
		}
		err := query.Query[Author]().Create(&author)
		if err != nil {
			b.Error(err)
		}

		_, err = query.Query[Author]().Limit(50).Get()
		if err != nil {
			b.Error(err)
		}
	}
}
