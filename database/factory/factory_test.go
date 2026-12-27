package factory

import (
	"testing"
	"time"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gradii/framework/contracts/database/factory"
	ormcontract "github.com/gradii/framework/contracts/database/orm"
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

type ZeroAttrModel struct {
	ID     uint
	Name   string
	Active bool
	Score  int
}

func (*ZeroAttrModel) Factory() factory.Factory { return &ZeroAttrModelFactory{} }

type ZeroAttrModelFactory struct{}

func (*ZeroAttrModelFactory) Definition() map[string]any {
	return map[string]any{
		"Name":   "DefaultName",
		"Active": true,
		"Score":  10,
	}
}

type recordedFactoryCreate struct {
	withoutEvents bool
	withZero      []string
	model         ZeroAttrModel
}

type recordingFactoryQuery struct {
	ormcontract.EngineQuery
	records       *[]recordedFactoryCreate
	nextID        *uint
	withoutEvents bool
	withZero      []string
}

func newRecordingFactoryQuery() (*recordingFactoryQuery, *[]recordedFactoryCreate) {
	records := &[]recordedFactoryCreate{}
	nextID := uint(1)
	return &recordingFactoryQuery{records: records, nextID: &nextID}, records
}

func (q *recordingFactoryQuery) NewSessionQuery() ormcontract.EngineQuery {
	return &recordingFactoryQuery{
		records:       q.records,
		nextID:        q.nextID,
		withoutEvents: q.withoutEvents,
	}
}

func (q *recordingFactoryQuery) WithoutEvents() ormcontract.EngineQuery {
	cp := *q
	cp.withoutEvents = true
	return &cp
}

func (q *recordingFactoryQuery) WithZero(columns ...string) ormcontract.EngineQuery {
	cp := *q
	cp.withZero = append(append([]string(nil), q.withZero...), columns...)
	return &cp
}

func (q *recordingFactoryQuery) Create(value any) error {
	m := value.(*ZeroAttrModel)
	if m.ID == 0 {
		m.ID = *q.nextID
		*q.nextID++
	}
	if !q.withoutEvents {
		m.Name = m.Name + "[event]"
	}
	*q.records = append(*q.records, recordedFactoryCreate{
		withoutEvents: q.withoutEvents,
		withZero:      append([]string(nil), q.withZero...),
		model:         *m,
	})
	return nil
}

func TestS6_VariadicAttributesMergeAndMakeReplacesPreExistingSlice(t *testing.T) {
	models := []ZeroAttrModel{{ID: 99, Name: "stale"}}
	err := NewFactoryImpl(nil).Count(2).Make(
		&models,
		map[string]any{"Name": "First", "Score": 5},
		nil,
		map[string]any{"Name": "Final", "Active": false},
	)
	require.NoError(t, err)
	require.Len(t, models, 2, "Make must allocate a fresh slice instead of appending to stale elements")
	for _, m := range models {
		assert.Equal(t, uint(0), m.ID)
		assert.Equal(t, "Final", m.Name)
		assert.False(t, m.Active)
		assert.Equal(t, 5, m.Score)
	}
}

func TestS6_CreateAndCreateQuietlyPreserveExplicitZerosAndFirePerModelCreate(t *testing.T) {
	t.Run("single model Create preserves explicit zero values and fires events", func(t *testing.T) {
		query, records := newRecordingFactoryQuery()
		var user ZeroAttrModel
		err := NewFactoryImpl(query).Create(
			&user,
			map[string]any{"Active": false},
			map[string]any{"Score": 0, "Name": ""},
		)
		require.NoError(t, err)
		require.Len(t, *records, 1)
		assert.False(t, (*records)[0].withoutEvents)
		assert.Equal(t, []string{"Active", "Name", "Score"}, (*records)[0].withZero)
		assert.Equal(t, uint(1), user.ID)
		assert.Equal(t, "[event]", user.Name)
		assert.False(t, user.Active)
		assert.Equal(t, 0, user.Score)
	})

	t.Run("slice and pointer slice Create persist per model and replace stale slice", func(t *testing.T) {
		query, records := newRecordingFactoryQuery()
		users := []ZeroAttrModel{{ID: 777, Name: "stale"}}
		err := NewFactoryImpl(query).Count(2).Create(&users, map[string]any{"Score": 0})
		require.NoError(t, err)
		require.Len(t, users, 2)
		require.Len(t, *records, 2)
		assert.Equal(t, uint(1), users[0].ID)
		assert.Equal(t, uint(2), users[1].ID)
		assert.Equal(t, "DefaultName[event]", users[0].Name)
		assert.Equal(t, []string{"Score"}, (*records)[0].withZero)
		assert.Equal(t, []string{"Score"}, (*records)[1].withZero)

		// Subsequent call without zero overrides must not inherit WithZero from earlier call.
		var ptrUsers []*ZeroAttrModel
		require.NoError(t, NewFactoryImpl(query).Count(2).CreateQuietly(&ptrUsers))
		require.Len(t, ptrUsers, 2)
		require.Len(t, *records, 4)
		assert.True(t, (*records)[2].withoutEvents)
		assert.Empty(t, (*records)[2].withZero)
		assert.Equal(t, "DefaultName", ptrUsers[0].Name)
		assert.Equal(t, uint(3), ptrUsers[0].ID)
		assert.Equal(t, uint(4), ptrUsers[1].ID)
	})

	t.Run("arrays and pointer arrays work with Create and CreateQuietly", func(t *testing.T) {
		query, records := newRecordingFactoryQuery()
		var arr [2]ZeroAttrModel
		require.NoError(t, NewFactoryImpl(query).Create(&arr, map[string]any{"Active": false}))
		require.Len(t, *records, 2)
		assert.Equal(t, uint(1), arr[0].ID)
		assert.Equal(t, uint(2), arr[1].ID)
		assert.False(t, arr[0].Active)
		assert.Equal(t, []string{"Active"}, (*records)[0].withZero)

		var ptrArr [2]*ZeroAttrModel
		require.NoError(t, NewFactoryImpl(query).Count(1).CreateQuietly(&ptrArr, map[string]any{"Score": 0}))
		require.NotNil(t, ptrArr[0])
		assert.Nil(t, ptrArr[1])
		assert.Equal(t, uint(3), ptrArr[0].ID)
		assert.Equal(t, "DefaultName", ptrArr[0].Name)
	})
}
