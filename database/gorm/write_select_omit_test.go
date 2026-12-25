package gorm

import (
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/errors"
)

type selectOmitUser struct {
	ID     uint
	Name   string
	Avatar string
}

func (selectOmitUser) TableName() string { return "users" }

func TestCreateAndSaveSelectOmitConflict(t *testing.T) {
	for _, operation := range []struct {
		name string
		run  func(contractsorm.EngineQuery, any) error
	}{
		{"Create", func(q contractsorm.EngineQuery, value any) error { return q.Create(value) }},
		{"Save", func(q contractsorm.EngineQuery, value any) error { return q.Save(value) }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			t.Run("raw select permits omit", func(t *testing.T) {
				query, recorder := newPostgresKeyQuery(t, &selectOmitUser{})
				recorder.returnLastInsertID(1)
				value := &selectOmitUser{Name: "kept", Avatar: "omitted"}

				require.NoError(t, operation.run(query.SelectRaw("count(*) as total").Omit("avatar"), value))
				assert.Equal(t, uint(1), value.ID)
				assert.Equal(t, 1, recorder.count())
				// The dialect returning clause (`returning "id"`) is pinned in the integration corpus
				// (tests/database/gorm) against the real Postgres grammar; the base grammar emits no
				// returning clause, and the driver name still rebinds "?" to "$1".
				assert.Equal(t, `insert into "users" ("name") values ($1)`, recorder.last(t).sql)
				assert.Equal(t, []driver.Value{"kept"}, recorder.last(t).args)
			})

			t.Run("named select conflicts with omit", func(t *testing.T) {
				query, recorder := newPostgresKeyQuery(t, &selectOmitUser{})
				err := operation.run(query.Select("name").Omit("avatar"), &selectOmitUser{Name: "kept"})
				assert.ErrorIs(t, err, errors.OrmQuerySelectAndOmitsConflict)
				assert.Equal(t, 0, recorder.count())
			})
		})
	}
}

func TestWildcardSelectionMatchesObserverAndWrite(t *testing.T) {
	for _, selection := range []struct {
		name    string
		columns []string
	}{
		{"default wildcard", nil},
		{"explicit wildcard", []string{"*"}},
		{"wildcard before column", []string{"*", "name"}},
		{"wildcard after column", []string{"name", "*"}},
	} {
		t.Run(selection.name, func(t *testing.T) {
			for _, changes := range []struct {
				name  string
				value any
			}{
				{"map", map[string]any{"name": "after", "avatar": ""}},
				{"struct", selectOmitUser{Name: "after"}},
				{"pointer", &selectOmitUser{Name: "after"}},
			} {
				t.Run(changes.name, func(t *testing.T) {
					model := &selectOmitUser{ID: 1, Name: "before", Avatar: "before"}
					query := compiledQuery(t, model).Select(selection.columns...).(*OrmBuilder)
					want := map[string]any{"name": "after", "avatar": ""}

					assignments, err := query.updateAssignments(changes.value)
					require.NoError(t, err)
					assert.Equal(t, want, assignments)

					assignments, err = query.saveAssignments(changes.value)
					require.NoError(t, err)
					assert.Equal(t, want, assignments)

					event := NewEvent(query, model, changes.value)
					assert.True(t, event.IsDirty())
					assert.True(t, event.IsDirty("name"))
					assert.True(t, event.IsDirty("avatar"))
					assert.Equal(t, "after", event.GetAttribute("name"))
					assert.Equal(t, "", event.GetAttribute("avatar"))
					assert.False(t, event.validColumn("unknown"))
				})
			}
		})
	}
}

// Select and Omit name columns the way a model does, so a Go field name has to be resolved to the
// column it maps to before the insert record — which is keyed by column — is filtered.
//
// Left unresolved, Select("Name") matched no key and so dropped every column, rendering an empty
// `insert into t () values ()` that every dialect rejects, and Omit("Name") deleted nothing, so an
// omitted value reached the row.
func TestFilterInsertColumnsResolvesGoFieldNames(t *testing.T) {
	selectQuery := compiledQuery(t, &SchemaOuter{}).Select("Name").(*OrmBuilder)

	records, err := selectQuery.insertRecords(&SchemaOuter{Name: "kept"})
	assert.NoError(t, err)
	if assert.Len(t, records, 1) {
		assert.Equal(t, "kept", records[0]["name"], `Select("Name") must keep the "name" column`)
		assert.NotEmpty(t, records[0], `Select("Name") must not drop every column`)
	}

	omitQuery := compiledQuery(t, &SchemaOuter{}).Omit("Name").(*OrmBuilder)

	records, err = omitQuery.insertRecords(&SchemaOuter{Name: "dropped"})
	assert.NoError(t, err)
	if assert.Len(t, records, 1) {
		_, present := records[0]["name"]
		assert.False(t, present, `Omit("Name") must drop the "name" column`)
	}
}

// A column named by its database name already matched, and a bare "*" selects every column, so it
// must restrict nothing rather than filter the record down to nothing.
func TestFilterInsertColumnsAcceptsDBColumnNamesAndWildcard(t *testing.T) {
	columnQuery := compiledQuery(t, &SchemaOuter{}).Select("name").(*OrmBuilder)

	records, err := columnQuery.insertRecords(&SchemaOuter{Name: "kept"})
	assert.NoError(t, err)
	if assert.Len(t, records, 1) {
		assert.Equal(t, "kept", records[0]["name"])
	}

	wildcardQuery := compiledQuery(t, &SchemaOuter{}).Select("*").(*OrmBuilder)

	records, err = wildcardQuery.insertRecords(&SchemaOuter{Name: "kept"})
	assert.NoError(t, err)
	if assert.Len(t, records, 1) {
		assert.Equal(t, "kept", records[0]["name"], `Select("*") must keep every column`)
	}
}

type withCountUpdateComment struct {
	ID     uint   `gorm:"column:id;primaryKey"`
	PostID uint   `gorm:"column:post_id"`
	Body   string `gorm:"column:body"`
}

func (withCountUpdateComment) TableName() string { return "wc_comments" }

type withCountUpdatePost struct {
	ID    uint   `gorm:"column:id;primaryKey"`
	Title string `gorm:"column:title"`
}

func (withCountUpdatePost) TableName() string { return "wc_posts" }

func (withCountUpdatePost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.HasMany{Related: &withCountUpdateComment{}, ForeignKey: "post_id"},
	}
}

func TestWithCountAndTableQualifiedWildcardDoNotRestrictUpdate(t *testing.T) {
	t.Run("table-qualified wildcard Select(users.*)", func(t *testing.T) {
		model := &selectOmitUser{ID: 1, Name: "before", Avatar: "before"}
		query := compiledQuery(t, model).Select("users.*").(*OrmBuilder)

		assignments, err := query.updateAssignments(map[string]any{"name": "after"})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"name": "after"}, assignments)

		assignments, err = query.saveAssignments(selectOmitUser{Name: "after"})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"name": "after", "avatar": ""}, assignments)
	})

	t.Run("WithCount followed by Update writes columns instead of filtering them out", func(t *testing.T) {
		post := &withCountUpdatePost{ID: 5, Title: "old"}
		q, recorder := newRecordingRelQuery(t, post)

		_, err := q.WithCount("Comments").Update("title", "updated")
		require.NoError(t, err)

		require.Equal(t, 1, recorder.count())
		assert.Equal(t, `update "wc_posts" set "title" = ? where "id" = ?`, recorder.at(t, 0).sql)
		assert.Equal(t, []driver.Value{"updated", int64(5)}, recorder.at(t, 0).args)
	})
}

type upsertUniqueIdModel struct {
	ID    string `gorm:"column:id;primaryKey"`
	Email string `gorm:"column:email"`
	Name  string `gorm:"column:name"`
}

func (upsertUniqueIdModel) TableName() string { return "upsert_uuid_users" }

func (upsertUniqueIdModel) UsesUniqueIds() bool { return true }

func (upsertUniqueIdModel) UniqueIds() []string { return []string{"id"} }

func (upsertUniqueIdModel) NewUniqueId() string { return "generated-uuid-1234" }

func TestUpsertExcludesAutoGeneratedUniqueIdsFromDefaultUpdates(t *testing.T) {
	t.Run("map rows without id exclude id from default update columns", func(t *testing.T) {
		query := compiledQuery(t, &upsertUniqueIdModel{})
		input := []map[string]any{
			{"email": "a@example.com", "name": "Alice"},
			{"email": "b@example.com", "name": "Bob"},
		}

		autoCols := query.autoGeneratedUpsertUniqueIdColumns(input)
		assert.Equal(t, map[string]bool{"id": true}, autoCols)

		records, err := query.insertRecords(input)
		require.NoError(t, err)
		query.addUpsertUniqueIds(records)
		assert.Equal(t, "generated-uuid-1234", records[0]["id"])
		assert.Equal(t, "generated-uuid-1234", records[1]["id"])

		updates, insertOnly, err := query.upsertUpdatesExcluding(records, nil, autoCols)
		require.NoError(t, err)
		assert.False(t, insertOnly)
		cols := make([]string, 0, len(updates))
		for _, u := range updates {
			cols = append(cols, u.Column)
		}
		assert.Equal(t, []string{"email", "name"}, cols)

		// Explicit update naming "id" is still honored.
		explicit, insertOnly, err := query.upsertUpdatesExcluding(records, []any{[]string{"id", "name"}}, autoCols)
		require.NoError(t, err)
		assert.False(t, insertOnly)
		explicitCols := make([]string, 0, len(explicit))
		for _, u := range explicit {
			explicitCols = append(explicitCols, u.Column)
		}
		assert.Equal(t, []string{"id", "name"}, explicitCols)
	})

	t.Run("struct rows with zero id exclude id while explicit struct id is kept", func(t *testing.T) {
		query := compiledQuery(t, &upsertUniqueIdModel{})

		zeroStructs := []upsertUniqueIdModel{
			{Email: "a@example.com", Name: "Alice"},
		}
		autoCols := query.autoGeneratedUpsertUniqueIdColumns(zeroStructs)
		assert.Equal(t, map[string]bool{"id": true}, autoCols)

		records, err := query.insertRecords(zeroStructs)
		require.NoError(t, err)
		assert.Equal(t, "generated-uuid-1234", records[0]["id"])

		updates, _, err := query.upsertUpdatesExcluding(records, nil, autoCols)
		require.NoError(t, err)
		cols := make([]string, 0, len(updates))
		for _, u := range updates {
			cols = append(cols, u.Column)
		}
		assert.Equal(t, []string{"email", "name"}, cols)

		explicitStructs := []upsertUniqueIdModel{
			{ID: "caller-supplied-uuid", Email: "a@example.com", Name: "Alice"},
		}
		assert.Nil(t, query.autoGeneratedUpsertUniqueIdColumns(explicitStructs))
	})
}
