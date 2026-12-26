package orm

import (
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/gradii/framework/support/carbon"
)

type TestModel struct {
	TestTimestamps
	ID uint `gorm:"primaryKey" json:"id"`
}

type TestTimestamps struct {
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" json:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" json:"updated_at"`
}

type TestStruct struct {
	ID   int `gorm:"primaryKey"`
	name string
}

type TestStructString struct {
	ID   string `gorm:"primaryKey"`
	name string
}

type TestStructUUID struct {
	ID   uuid.UUID `gorm:"primaryKey"`
	name string
}

type TestStructUntaggedID struct {
	ID   int
	name string
}

type TestStructNoPK struct {
	Code int
	name string
}

func TestGetID(t *testing.T) {
	tests := []struct {
		description string
		setup       func(description string)
	}{
		{
			description: "return value",
			setup: func(description string) {
				type User struct {
					ID     uint `gorm:"primaryKey"`
					Name   string
					Avatar string
				}
				user := User{}
				user.ID = 1
				assert.Equal(t, uint(1), GetID(&user), description)
			},
		},
		{
			description: "return value when struct has primaryKey in Model",
			setup: func(description string) {
				type User struct {
					TestModel
					Name   string
					Avatar string
				}
				user := User{}
				user.ID = 1
				assert.Equal(t, uint(1), GetID(&user), description)
			},
		},
		{
			description: "return nil when struct has no primaryKey",
			setup: func(description string) {
				type User struct {
					Name   string
					Avatar string
				}
				user := User{}
				assert.Nil(t, GetID(&user), description)
			},
		},
		{
			description: "return value when struct has primaryKey directly",
			setup: func(description string) {
				type User struct {
					ID     uint `gorm:"primaryKey"`
					Name   string
					Avatar string
				}
				user := User{}
				user.ID = 1
				assert.Equal(t, uint(1), GetID(user), description)
			},
		},
		{
			description: "return nil when model is nil",
			setup: func(description string) {
				assert.Nil(t, GetID(nil), description)
			},
		},
		{
			// A slice destination carries no single model to read a key from. It must report no
			// key rather than panic on NumField, so the batch destinations Save and ToSql.Save
			// accept reach their insert branch.
			description: "return nil when the destination is a slice",
			setup: func(description string) {
				assert.Nil(t, GetID([]TestModel{{ID: 1}}), description)
				assert.Nil(t, GetID(&[]TestModel{{ID: 1}}), description)
				assert.Nil(t, GetID([]map[string]any{{"id": 1}}), description)
			},
		},
		{
			description: "typed-nil and multi-pointer models never panic and resolve keys accurately",
			setup: func(description string) {
				var nilPtr *TestStruct
				var nilPtrPtr **TestStruct
				assert.Nil(t, GetID(nilPtr), description)
				assert.Nil(t, GetID(nilPtrPtr), description)

				val := &TestStruct{ID: 42}
				assert.Equal(t, 42, GetID(&val), description)
			},
		},
		{
			description: "anonymous pointer-to-struct embeds and explicit primaryKey priority over untagged ID",
			setup: func(description string) {
				type BasePtrPK struct {
					Code string `gorm:"primaryKey"`
				}
				type WithPtrEmbed struct {
					*BasePtrPK
					ID   uint
					Name string
				}
				assert.Nil(t, GetID(&WithPtrEmbed{BasePtrPK: nil, ID: 99}), "nil *BasePtrPK with explicit primaryKey must return nil rather than falling back to non-PK ID")
				assert.Nil(t, GetID(&WithPtrEmbed{BasePtrPK: &BasePtrPK{Code: ""}, ID: 99}), "zero explicit primaryKey must return nil")
				assert.Equal(t, "k-7", GetID(&WithPtrEmbed{BasePtrPK: &BasePtrPK{Code: "k-7"}, ID: 99}), description)

				type BasePtrUntagged struct {
					ID uint
				}
				type WithUntaggedPtrEmbed struct {
					*BasePtrUntagged
					Name string
				}
				assert.Nil(t, GetID(&WithUntaggedPtrEmbed{BasePtrUntagged: nil}), description)
				assert.Equal(t, uint(19), GetID(&WithUntaggedPtrEmbed{BasePtrUntagged: &BasePtrUntagged{ID: 19}}), description)
			},
		},
	}
	for _, test := range tests {
		test.setup(test.description)
	}
}

func TestGetIDByReflect(t *testing.T) {
	tests := []struct {
		description string
		setup       func(description string)
	}{
		{
			description: "TestStruct.ID type int",
			setup: func(description string) {
				ts := TestStruct{ID: 1, name: "name"}
				v := reflect.ValueOf(ts)
				tpe := reflect.TypeOf(ts)

				result := GetIDByReflect(tpe, v)

				assert.Equal(t, 1, result)
			},
		},
		{
			description: "TestStruct.ID type string",
			setup: func(description string) {
				ts := TestStructString{ID: "goravel", name: "name"}
				v := reflect.ValueOf(ts)
				tpe := reflect.TypeOf(ts)

				result := GetIDByReflect(tpe, v)

				assert.Equal(t, "goravel", result)
			},
		},
		{
			description: "TestStruct.ID type UUID",
			setup: func(description string) {
				id := uuid.New()
				ts := TestStructUUID{ID: id, name: "name"}
				v := reflect.ValueOf(ts)
				tpe := reflect.TypeOf(ts)

				result := GetIDByReflect(tpe, v)

				assert.Equal(t, id, result)
			},
		},
		{
			description: "TestStruct with untagged ID falls back to ID field",
			setup: func(description string) {
				ts := TestStructUntaggedID{ID: 1, name: "name"}
				v := reflect.ValueOf(ts)
				tpe := reflect.TypeOf(ts)

				result := GetIDByReflect(tpe, v)

				assert.Equal(t, 1, result)
				assert.Nil(t, GetID(TestStructUntaggedID{ID: 0, name: "zero"}))
			},
		},
		{
			description: "TestStruct without primaryKey or ID",
			setup: func(description string) {
				ts := TestStructNoPK{Code: 1, name: "name"}
				v := reflect.ValueOf(ts)
				tpe := reflect.TypeOf(ts)

				result := GetIDByReflect(tpe, v)

				assert.Nil(t, result)
			},
		},
		{
			description: "TestStruct.ID type Submodel Id String",
			setup: func(description string) {
				id := "testId"
				type User struct {
					TestStructString
					Name string
				}

				ts := User{Name: "name"}
				ts.ID = id
				v := reflect.ValueOf(ts)
				tpe := reflect.TypeOf(ts)

				result := GetIDByReflect(tpe, v)

				assert.Equal(t, id, result)
			},
		},
		{
			description: "TestStruct.ID type SubSubmodel Id String",
			setup: func(description string) {
				id := "testId"
				type UserFirst struct {
					TestStructString
					Name string
				}
				type UserSecond struct {
					UserFirst
					Avatar string
				}

				ts := UserSecond{}
				ts.ID = id
				v := reflect.ValueOf(ts)
				tpe := reflect.TypeOf(ts)

				result := GetIDByReflect(tpe, v)

				assert.Equal(t, id, result)
			},
		},
	}
	for _, test := range tests {
		test.setup(test.description)
	}
}
