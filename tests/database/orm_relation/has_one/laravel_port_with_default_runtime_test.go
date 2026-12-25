package has_one

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHasOne_HasOneWithDefaultRuntimeChaining(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneSeedUser(t, tx)

	// Laravel: $user->phone()->withDefault()->getResults() — a miss materialises the fresh related
	// instance with the FK pre-set to the parent key; nothing is persisted.
	phone, err := tx.HasOne[hasOnePhone](&user, "Phone").WithDefault(true).GetResults()
	require.NoError(t, err)
	require.NotNil(t, phone)
	assert.Equal(t, user.ID, phone.ForeignKey)
	assert.Empty(t, phone.Name)
	assert.Zero(t, phone.ID, "the default is never persisted")

	// The call-time slot replaces a declared default; without the call the declaration still applies.
	declared := hasOneDefaultUser{Username: "declared"}
	require.NoError(t, tx.Query[hasOneDefaultUser]().Create(&declared))

	runtimePhone, err := tx.HasOne[hasOnePhone](&declared, "Phone").WithDefault(map[string]any{"name": "runtime"}).GetResults()
	require.NoError(t, err)
	require.NotNil(t, runtimePhone)
	assert.Equal(t, "runtime", runtimePhone.Name)
	assert.Equal(t, declared.ID, runtimePhone.ForeignKey)

	declaredPhone, err := tx.HasOne[hasOnePhone](&declared, "Phone").GetResults()
	require.NoError(t, err)
	require.NotNil(t, declaredPhone)
	assert.Equal(t, declared.ID, declaredPhone.ForeignKey)
	assert.Empty(t, declaredPhone.Name, "the declaration's default carries no attributes")

	// A real row always wins over the call-time default.
	existing := hasOnePhone{ForeignKey: user.ID, Name: "phone-1"}
	require.NoError(t, tx.Query[hasOnePhone]().Create(&existing))

	hit, err := tx.HasOne[hasOnePhone](&user, "Phone").WithDefault(map[string]any{"name": "runtime"}).GetResults()
	require.NoError(t, err)
	require.NotNil(t, hit)
	assert.Equal(t, "phone-1", hit.Name)
	assert.Equal(t, existing.ID, hit.ID)
}
