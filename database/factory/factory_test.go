package factory

import (
	"testing"
	"time"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gradii/framework/contracts/database/factory"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

type Model struct {
	ID uint `gorm:"primaryKey" json:"id"`
	Timestamps
}

type SoftDeletes struct {
	DeletedAt databaseorm.DeletedAt `gorm:"column:deleted_at" json:"deleted_at"`
}

type Timestamps struct {
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" json:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" json:"updated_at"`
}

type User struct {
	Model
	SoftDeletes
	Name   string
	Avatar string
}

func (u *User) Factory() factory.Factory {
	return &UserFactory{}
}

type UserFactory struct {
}

func (u *UserFactory) Definition() map[string]any {
	faker := gofakeit.New(0)
	return map[string]any{
		"Name":      faker.Name(),
		"Avatar":    faker.Email(),
		"CreatedAt": carbon.NewDateTime(carbon.Now()),
		"UpdatedAt": carbon.NewDateTime(carbon.Now()),
		"DeletedAt": databaseorm.DeletedAt{Time: time.Now(), Valid: true},
	}
}

type House struct {
	Model
	Name          string
	HouseableID   uint
	HouseableType string
}

func TestGetRawAttributes(t *testing.T) {
	var house House
	attributes, err := getRawAttributes(&house)
	assert.NotNil(t, err)
	assert.Nil(t, attributes)

	var user User
	attributes, err = getRawAttributes(&user)
	assert.Nil(t, err)
	assert.NotNil(t, attributes)

	var user1 User
	attributes, err = getRawAttributes(&user1, map[string]any{
		"Avatar": "avatar",
	})
	assert.Nil(t, err)
	assert.NotNil(t, attributes)
	assert.True(t, len(attributes["Name"].(string)) > 0)
	assert.Equal(t, "avatar", attributes["Avatar"].(string))
	assert.NotNil(t, attributes["CreatedAt"])
	assert.NotNil(t, attributes["UpdatedAt"])
	assert.NotNil(t, attributes["DeletedAt"])
}

type MappedModel struct {
	*Model
	Label   string `gorm:"column:full_name" db:"display_name"`
	Address *MappedAddress
	Friends []*MappedAddress
	Tags    map[string][]string
}

type MappedAddress struct {
	Name string `gorm:"column:label"`
}

func (*MappedModel) Factory() factory.Factory { return &MappedModelFactory{} }

type MappedModelFactory struct{}

func (*MappedModelFactory) Definition() map[string]any {
	return map[string]any{
		"ID": uint(7), "Label": "default", "CreatedAt": carbon.NewDateTime(carbon.Now()),
	}
}

func TestMakeMapsFieldNamesAndEmbeddedPointers(t *testing.T) {
	var model MappedModel
	require.NoError(t, NewFactoryImpl(nil).Make(&model, map[string]any{"Label": "override"}))
	require.NotNil(t, model.Model)
	assert.Equal(t, uint(7), model.ID)
	assert.Equal(t, "override", model.Label)
	require.NotNil(t, model.CreatedAt)
	assert.False(t, model.CreatedAt.IsZero())
}

func TestMakeCountKeepsDestinationsIndependent(t *testing.T) {
	var models []MappedModel
	require.NoError(t, NewFactoryImpl(nil).Count(2).Make(&models))
	require.Len(t, models, 2)
	assert.NotSame(t, models[0].Model, models[1].Model)
	assert.NotSame(t, models[0].CreatedAt, models[1].CreatedAt)
	assert.Equal(t, "default", models[0].Label)
	assert.Equal(t, "default", models[1].Label)
}

func TestMakeMapsNestedAttributes(t *testing.T) {
	var model MappedModel
	err := NewFactoryImpl(nil).Make(&model, map[string]any{
		"Address": map[string]any{"Name": "Home"},
		"Friends": []any{map[string]any{"Name": "Alice"}, map[string]any{"Name": "Bob"}},
		"Tags":    map[string]any{"roles": []any{"staff", "editor"}},
	})
	require.NoError(t, err)
	assert.Equal(t, &MappedAddress{Name: "Home"}, model.Address)
	assert.Equal(t, []*MappedAddress{{Name: "Alice"}, {Name: "Bob"}}, model.Friends)
	assert.Equal(t, map[string][]string{"roles": {"staff", "editor"}}, model.Tags)
}

type NilDefinitionModel struct {
	Name string
}

func (*NilDefinitionModel) Factory() factory.Factory { return &NilDefinitionFactory{} }

type NilDefinitionFactory struct{}

func (*NilDefinitionFactory) Definition() map[string]any { return nil }

type NilFactoryModel struct {
	Name string
}

func (*NilFactoryModel) Factory() factory.Factory { return nil }

type SharedMapFactory struct {
	shared map[string]any
}

func (s *SharedMapFactory) Definition() map[string]any { return s.shared }

type SharedMapModel struct {
	Name string
	Role string
}

var sharedDefinition = map[string]any{"Name": "Default", "Role": "member"}

func (*SharedMapModel) Factory() factory.Factory {
	return &SharedMapFactory{shared: sharedDefinition}
}

func TestMakeNilDefinitionMergesOverrideAttributesWithoutPanic(t *testing.T) {
	var model NilDefinitionModel
	require.NoError(t, NewFactoryImpl(nil).Make(&model, map[string]any{"Name": "Alice"}))
	assert.Equal(t, "Alice", model.Name)

	// Without override attributes, nil Definition still reports missing attributes.
	var missing NilDefinitionModel
	assert.ErrorIs(t, NewFactoryImpl(nil).Make(&missing), errors.OrmFactoryMissingAttributes)
}

func TestGetRawAttributesClonesDefinitionBeforeMerging(t *testing.T) {
	var m1, m2 SharedMapModel
	require.NoError(t, NewFactoryImpl(nil).Make(&m1, map[string]any{"Role": "admin"}))
	require.NoError(t, NewFactoryImpl(nil).Make(&m2))

	assert.Equal(t, "admin", m1.Role)
	assert.Equal(t, "member", m2.Role)
	assert.Equal(t, "member", sharedDefinition["Role"])
}

func TestMakeSupportsPointerSlicesAndArrays(t *testing.T) {
	var ptrModels []*MappedModel
	require.NoError(t, NewFactoryImpl(nil).Count(3).Make(&ptrModels, map[string]any{"Label": "ptr-item"}))
	require.Len(t, ptrModels, 3)
	for i := range ptrModels {
		require.NotNil(t, ptrModels[i])
		assert.Equal(t, "ptr-item", ptrModels[i].Label)
	}
	assert.NotSame(t, ptrModels[0], ptrModels[1])

	var arrModels [2]MappedModel
	require.NoError(t, NewFactoryImpl(nil).Make(&arrModels, map[string]any{"Label": "arr-item"}))
	assert.Equal(t, "arr-item", arrModels[0].Label)
	assert.Equal(t, "arr-item", arrModels[1].Label)

	var ptrArrModels [2]*MappedModel
	require.NoError(t, NewFactoryImpl(nil).Count(1).Make(&ptrArrModels, map[string]any{"Label": "ptr-arr"}))
	require.NotNil(t, ptrArrModels[0])
	assert.Equal(t, "ptr-arr", ptrArrModels[0].Label)
	assert.Nil(t, ptrArrModels[1])
}

func TestFactoryNilAndInvalidDestinationGuards(t *testing.T) {
	fac := NewFactoryImpl(nil)

	assert.ErrorIs(t, fac.Make(nil), errors.OrmQueryModelNotPointer)
	assert.ErrorIs(t, fac.Make(MappedModel{}), errors.OrmQueryModelNotPointer)
	var typedNil *MappedModel
	assert.ErrorIs(t, fac.Make(typedNil), errors.OrmQueryModelNotPointer)

	var nilFacModel NilFactoryModel
	assert.ErrorIs(t, fac.Make(&nilFacModel, map[string]any{"Name": "x"}), errors.OrmFactoryMissingAttributes)

	var model MappedModel
	assert.ErrorIs(t, fac.Create(&model), errors.OrmInstanceNotInitialized)
	assert.ErrorIs(t, fac.CreateQuietly(&model), errors.OrmInstanceNotInitialized)
}
