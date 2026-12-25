package belongs_to_many_create_or_first

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// This file closes the last pin the round-11 gate left open (candidate 39): the branch of
// createOrFirstMany2Many that only a genuine read/write divergence reaches.
func TestBelongsToManyCreateOrFirst_WritePdoRelookupReadsPastAStaleReader(t *testing.T) {
	dir := t.TempDir()
	writeDsn := "file:" + filepath.ToSlash(filepath.Join(dir, "write.db")) + "?_pragma=foreign_keys(1)"
	readDsn := "file:" + filepath.ToSlash(filepath.Join(dir, "read.db")) + "?_pragma=foreign_keys(1)"

	split := newSplitRelationQuery(t, writeDsn, readDsn)

	// Schema in BOTH files; the winning rows only in the writer. The reader is a stale replica: its
	// related_table and pivot_table are empty, so a read routed here returns nothing.
	belongsToManyCreateOrFirstSchema(t, split.tx)
	for _, statement := range belongsToManyCreateOrFirstSchemaStatements() {
		_, err := split.reader.ExecContext(context.Background(), statement)
		require.NoError(t, err, statement)
	}

	seed := belongsToManyCreateOrFirstRelated{ID: 456, Attr: "foo", Val: "bar"}
	require.NoError(t, split.tx.Query[belongsToManyCreateOrFirstRelated]().Create(&seed))
	source := &belongsToManyCreateOrFirstSource{ID: 123}
	require.NoError(t, split.tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").Attach([]any{uint64(456)}))

	// Fixture self-check: a plain read through the split handle must NOT see the writer's committed
	// row. If it does, the reader pool collapsed onto the writer and this test would be vacuous.
	stale, err := split.tx.Query[belongsToManyCreateOrFirstRelated]().Where("attr", "foo").First()
	require.NoError(t, err)
	assert.Nil(t, stale, "the reader must miss the writer's row — otherwise the read/write split is not in effect")

	// createOrFirst: the related insert trips related_table's unique index, the plain
	// read-back runs on the READER and misses, and the write-PDO relookup returns the
	// winner — over the writer (oracle: leg 3, BelongsToMany.php:694) — instead of re-raising.
	result, err := split.tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint64(456), result.ID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val, "$values are not applied to the row the write read-back returns")
	assert.Equal(t, uint64(123), result.Pivot.SourceID, "the write-PDO relookup hydrates the pivot")
	assert.Equal(t, uint64(456), result.Pivot.RelatedID)

	// The violation path wrote nothing: the winner's row count is unchanged on the writer, the reader
	// stays empty, and the existing pivot row is untouched.
	assert.Equal(t, int64(1), countRows(t, split.writer, "related_table"), "no related row may be inserted on the violation path")
	assert.Equal(t, int64(0), countRows(t, split.reader, "related_table"), "the reader replica must stay empty")
	assert.Equal(t, int64(1), countRows(t, split.writer, "pivot_table"), "the existing pivot row is untouched")
	assert.Equal(t, int64(0), countRows(t, split.reader, "pivot_table"), "the reader replica must stay empty")
}
