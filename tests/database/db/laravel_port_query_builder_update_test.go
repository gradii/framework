package db

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/support/collect"
)

// This file ports Laravel's tests/Integration/Database/QueryBuilderUpdateTest.php (12.x) onto the
// framework DB query builder (`contracts/database/db`), running against a real sqlite database.

type qbUpdateStringStatus string

const (
	qbUpdateStringStatusDraft qbUpdateStringStatus = "draft"
)

func (s qbUpdateStringStatus) EnumName() string { return string(s) }
func (s qbUpdateStringStatus) EnumValue() any   { return string(s) }

type qbExampleRow struct {
	ID      int64   `db:"id"`
	Name    *string `db:"name"`
	Title   *string `db:"title"`
	Status  *string `db:"status"`
	Credits *int64  `db:"credits"`
	Payload *string `db:"payload"`
}

func newQueryBuilderUpdateDB(t *testing.T) contractsdb.DB {
	t.Helper()

	conn := newSQLiteIntegrationDB(t)
	runDBSchema(t, conn,
		`create table example (id integer primary key autoincrement, name varchar null, title varchar null, status varchar null, credits integer null, payload json null)`,
		`create table example_credits (id integer primary key autoincrement, example_id integer not null, credits integer not null)`,
	)
	return conn
}

func TestQueryBuilderUpdate_BasicUpdateForJson(t *testing.T) {
	t.Run("payload_from_slice", func(t *testing.T) {
		conn := newQueryBuilderUpdateDB(t)
		_, err := conn.Table("example").Insert(map[string]any{
			"name":  "Taylor Otwell",
			"title": "Mr.",
		})
		require.NoError(t, err)

		_, err = conn.Table("example").Update(map[string]any{
			"payload": []string{"Laravel", "Founder"},
		})
		require.NoError(t, err)

		var row qbExampleRow
		require.NoError(t, conn.Table("example").First(&row))
		require.NotNil(t, row.Name)
		assert.Equal(t, "Taylor Otwell", *row.Name)
		require.NotNil(t, row.Title)
		assert.Equal(t, "Mr.", *row.Title)
		require.NotNil(t, row.Payload)
		assert.JSONEq(t, `["Laravel","Founder"]`, *row.Payload)
	})

	t.Run("payload_from_collection", func(t *testing.T) {
		conn := newQueryBuilderUpdateDB(t)
		_, err := conn.Table("example").Insert(map[string]any{
			"name":  "Taylor Otwell",
			"title": "Mr.",
		})
		require.NoError(t, err)

		_, err = conn.Table("example").Update(map[string]any{
			"payload": collect.New("Laravel", "Founder").All(),
		})
		require.NoError(t, err)

		var row qbExampleRow
		require.NoError(t, conn.Table("example").First(&row))
		require.NotNil(t, row.Name)
		assert.Equal(t, "Taylor Otwell", *row.Name)
		require.NotNil(t, row.Title)
		assert.Equal(t, "Mr.", *row.Title)
		require.NotNil(t, row.Payload)
		assert.JSONEq(t, `["Laravel","Founder"]`, *row.Payload)
	})

	t.Run("status_from_backed_enum", func(t *testing.T) {
		conn := newQueryBuilderUpdateDB(t)
		_, err := conn.Table("example").Insert(map[string]any{
			"name":  "Taylor Otwell",
			"title": "Mr.",
		})
		require.NoError(t, err)

		_, err = conn.Table("example").Update(map[string]any{
			"status": qbUpdateStringStatusDraft,
		})
		require.NoError(t, err)

		var row qbExampleRow
		require.NoError(t, conn.Table("example").First(&row))
		require.NotNil(t, row.Name)
		assert.Equal(t, "Taylor Otwell", *row.Name)
		require.NotNil(t, row.Title)
		assert.Equal(t, "Mr.", *row.Title)
		require.NotNil(t, row.Status)
		assert.Equal(t, "draft", *row.Status)
	})

	t.Run("payload_json_path_selector", func(t *testing.T) {
		conn := newQueryBuilderUpdateDB(t)
		_, err := conn.Table("example").Insert(map[string]any{
			"name":  "Taylor Otwell",
			"title": "Mr.",
		})
		require.NoError(t, err)

		_, err = conn.Table("example").Update(map[string]any{
			"payload->name":  "Laravel",
			"payload->roles": []string{"Laravel", "Founder"},
		})
		require.NoError(t, err)

		var row qbExampleRow
		require.NoError(t, conn.Table("example").First(&row))
		require.NotNil(t, row.Name)
		assert.Equal(t, "Taylor Otwell", *row.Name)
		require.NotNil(t, row.Title)
		assert.Equal(t, "Mr.", *row.Title)
		require.NotNil(t, row.Payload)
		assert.JSONEq(t, `{"name":"Laravel","roles":["Laravel","Founder"]}`, *row.Payload)
	})
}

func TestQueryBuilderUpdate_SubqueryUpdate(t *testing.T) {
	conn := newQueryBuilderUpdateDB(t)

	_, err := conn.Table("example").Insert([]map[string]any{
		{"name": "Taylor Otwell", "title": "Mr."},
		{"name": "Tim MacDonald", "title": "Mr."},
	})
	require.NoError(t, err)

	_, err = conn.Table("example_credits").Insert([]map[string]any{
		{"example_id": 1, "credits": 10},
		{"example_id": 1, "credits": 20},
	})
	require.NoError(t, err)

	var before []qbExampleRow
	require.NoError(t, conn.Table("example").OrderBy("id").Get(&before))
	require.Len(t, before, 2)
	assert.Nil(t, before[0].Credits)
	assert.Nil(t, before[1].Credits)

	_, err = conn.Table("example").Update(map[string]any{
		"credits": conn.Table("example_credits").
			SelectRaw("sum(credits)").
			WhereColumn("example_credits.example_id", "example.id"),
	})
	require.NoError(t, err)

	var after []qbExampleRow
	require.NoError(t, conn.Table("example").OrderBy("id").Get(&after))
	require.Len(t, after, 2)
	require.NotNil(t, after[0].Name)
	assert.Equal(t, "Taylor Otwell", *after[0].Name)
	require.NotNil(t, after[0].Credits)
	assert.Equal(t, int64(30), *after[0].Credits)

	require.NotNil(t, after[1].Name)
	assert.Equal(t, "Tim MacDonald", *after[1].Name)
	assert.Nil(t, after[1].Credits)
}
