package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestModel_WithZeroRoundTrip runs the struct write rule against a real sqlite database. A keyed Save
// leaves a zero field out, so the stored value survives; WithZero names the column, so the zero is
// written. No loaded values are tracked (user decision, 2026-11-06), so both saves update.
func TestModel_WithZeroRoundTrip(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	seeded := modelDirtyProcessUser{Name: "old", Foo: 7}
	require.NoError(t, tx.Query[modelDirtyProcessUser]().Create(&seeded))

	require.NoError(t, tx.Query[modelDirtyProcessUser]().Save(&modelDirtyProcessUser{ID: seeded.ID, Name: "new"}))
	kept, err := tx.Query[modelDirtyProcessUser]().Where("id", seeded.ID).First()
	require.NoError(t, err)
	require.NotNil(t, kept)
	assert.Equal(t, "new", kept.Name)
	assert.Equal(t, 7, kept.Foo, "an unnamed zero field is not written")

	require.NoError(t, tx.Query[modelDirtyProcessUser]().WithZero("foo").Save(&modelDirtyProcessUser{ID: seeded.ID, Name: "new"}))
	cleared, err := tx.Query[modelDirtyProcessUser]().Where("id", seeded.ID).First()
	require.NoError(t, err)
	require.NotNil(t, cleared)
	assert.Equal(t, 0, cleared.Foo, "WithZero writes the named zero")
}
