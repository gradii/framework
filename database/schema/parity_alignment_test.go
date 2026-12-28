package schema

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gradii/framework/contracts/database/driver"
	contractsschema "github.com/gradii/framework/contracts/database/schema"
	"github.com/gradii/framework/database/query/processors"
	"github.com/gradii/framework/errors"
)

type metadataCaptureGrammar struct {
	driver.Grammar
	lastQuery driver.SchemaMetadataQuery
}

func (g *metadataCaptureGrammar) CompileSchemaMetadata(query driver.SchemaMetadataQuery) (driver.SchemaStatement, error) {
	g.lastQuery = query
	return driver.SchemaStatement{SQL: "SELECT metadata"}, nil
}

func (g *metadataCaptureGrammar) CurrentSchemas(string) []string { return nil }

type metadataStubTx struct {
	scopeTestSession
	rows []processors.Row
}

func (t *metadataStubTx) SelectFromWriteConnection(dest any, _ string, _ ...any) error {
	*(dest.(*[]processors.Row)) = t.rows
	return nil
}

type testMigrationStub struct {
	sig string
}

func (m testMigrationStub) Signature() string { return m.sig }
func (m testMigrationStub) Up() error         { return nil }
func (m testMigrationStub) Down() error       { return nil }

func TestS2_MetadataTableLeavesUnqualifiedSchemaEmptyForLiveSessionResolution(t *testing.T) {
	grammar := &metadataCaptureGrammar{}
	s := &Schema{
		schema:         "configured_static_schema",
		prefix:         "app_",
		grammar:        grammar,
		queryProcessor: &processors.BaseProcessor{},
		executor:       &metadataStubTx{rows: []processors.Row{{"exists": true}}},
	}

	namespace, table, err := s.metadataTable("users")
	require.NoError(t, err)
	assert.Equal(t, "", namespace)
	assert.Equal(t, "app_users", table)

	namespace, table, err = s.metadataTable("custom.users")
	require.NoError(t, err)
	assert.Equal(t, "custom", namespace)
	assert.Equal(t, "app_users", table)

	_, _, err = s.metadataTable("a.b.c")
	assert.ErrorIs(t, err, errors.SchemaErrorReferenceFormat)

	assert.True(t, s.HasTable("users"))
	assert.Equal(t, "", grammar.lastQuery.Schema)
	assert.Equal(t, "app_users", grammar.lastQuery.Table)

	assert.True(t, s.HasTable("tenant.users"))
	assert.Equal(t, "tenant", grammar.lastQuery.Schema)
	assert.Equal(t, "app_users", grammar.lastQuery.Table)
}

func TestS4_ForeignIDConstrainedPluralizesBaseRegardlessOfSuffix(t *testing.T) {
	t.Run("column without _id suffix pluralizes column name", func(t *testing.T) {
		bp := NewBlueprint(nil, "goravel_", "posts")
		bp.ForeignID("author").Constrained("", "", "")

		var fkCmd *driver.Command
		for _, c := range bp.commands {
			if c.Name == "foreign" {
				fkCmd = c
				break
			}
		}
		require.NotNil(t, fkCmd)
		assert.Equal(t, "authors", fkCmd.On)
		assert.Equal(t, []string{"id"}, fkCmd.References)
	})

	t.Run("custom referenced column without matching suffix does not produce empty table", func(t *testing.T) {
		bp := NewBlueprint(nil, "goravel_", "posts")
		bp.ForeignID("user_id").Constrained("", "uuid", "")

		var fkCmd *driver.Command
		for _, c := range bp.commands {
			if c.Name == "foreign" {
				fkCmd = c
				break
			}
		}
		require.NotNil(t, fkCmd)
		assert.Equal(t, "user_ids", fkCmd.On)
		assert.Equal(t, []string{"uuid"}, fkCmd.References)
	})

	t.Run("custom referenced column with matching suffix strips suffix and pluralizes", func(t *testing.T) {
		bp := NewBlueprint(nil, "goravel_", "posts")
		bp.ForeignUuid("author_uuid").Constrained("", "uuid", "")

		var fkCmd *driver.Command
		for _, c := range bp.commands {
			if c.Name == "foreign" {
				fkCmd = c
				break
			}
		}
		require.NotNil(t, fkCmd)
		assert.Equal(t, "authors", fkCmd.On)
		assert.Equal(t, []string{"uuid"}, fkCmd.References)
	})
}

func TestS5_HasIndexCaseInsensitiveTypeAndContinuesPastNonMatchingType(t *testing.T) {
	grammar := &metadataCaptureGrammar{}
	tx := &metadataStubTx{
		rows: []processors.Row{
			{"name": "users_email_index", "columns": []string{"email"}, "type": "btree", "unique": false, "primary": false},
			{"name": "users_email_unique", "columns": []string{"email"}, "type": "btree", "unique": true, "primary": false},
			{"name": "users_pkey", "columns": []string{"id"}, "type": "btree", "unique": true, "primary": true},
		},
	}
	s := &Schema{
		grammar:        grammar,
		queryProcessor: &processors.BaseProcessor{},
		executor:       tx,
	}

	// Continues past non-unique index on ["email"] to find unique index on ["email"].
	assert.True(t, s.HasIndex("users", []string{"email"}, "unique"))
	assert.True(t, s.HasIndex("users", []string{"email"}, "UNIQUE"))
	assert.False(t, s.HasIndex("users", []string{"email"}, "primary"))

	// Case-insensitive index type matching.
	assert.True(t, s.HasIndex("users", "users_email_index", "BTREE"))
	assert.True(t, s.HasIndex("users", []string{"id"}, "PRIMARY"))
}

func TestS7_4_SchemaRegisterDeduplicatesAcrossMultipleCalls(t *testing.T) {
	s := &Schema{}
	m1 := testMigrationStub{sig: "2026_01_01_create_users"}
	m2 := testMigrationStub{sig: "2026_01_02_create_posts"}
	m3 := testMigrationStub{sig: "2026_01_03_create_comments"}

	s.Register([]contractsschema.Migration{m1, m2})
	s.Register([]contractsschema.Migration{m2, m3, m1})

	migrations := s.Migrations()
	require.Len(t, migrations, 3)
	assert.Equal(t, "2026_01_01_create_users", migrations[0].Signature())
	assert.Equal(t, "2026_01_02_create_posts", migrations[1].Signature())
	assert.Equal(t, "2026_01_03_create_comments", migrations[2].Signature())
}
