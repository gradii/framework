package orm

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

type touchingTestUser struct {
	Model

	Email string
}

type touchingTestPost struct {
	Model

	Name string
}

type touchingTestTimestampsOnly struct {
	ID string `gorm:"primaryKey"`
	Timestamps
}

type touchingTestNoTimestamps struct {
	Name string
}

type touchingTestUnexportedBase struct {
	Model
}

type touchingTestChildOfUnexportedBase struct {
	touchingTestUnexportedBase

	Name string
}

func TestIsIgnoringTouch_ModelWithUpdatedAtIsTouchable(t *testing.T) {
	assert.False(t, IsIgnoringTouch(&touchingTestUser{}))
	assert.False(t, IsIgnoringTouch(&touchingTestPost{}))
	assert.False(t, IsIgnoringTouch(touchingTestUser{}))
	assert.False(t, IsIgnoringTouch(&touchingTestTimestampsOnly{}))
}

func TestIsIgnoringTouch_ModelWithoutUpdatedAtIgnoresTouches(t *testing.T) {
	assert.True(t, IsIgnoringTouch(&touchingTestNoTimestamps{}))
	assert.False(t, IsIgnoringTouch(nil))
	assert.False(t, IsIgnoringTouch("not-a-model"))
}

func TestIsIgnoringTouch_ScopedIgnoredTypes(t *testing.T) {
	userOnly := ModelTypesOf(&touchingTestUser{})
	assert.True(t, IsIgnoringTouch(&touchingTestUser{}, userOnly...))
	assert.False(t, IsIgnoringTouch(&touchingTestPost{}, userOnly...))
	assert.False(t, IsIgnoringTouch(&touchingTestTimestampsOnly{}, userOnly...))

	// Ignoring the base Model ignores every model that embeds Model, while leaving
	// Timestamps-only models untouched unless Timestamps or wildcard ignore is active.
	baseIgnored := ModelTypesOf(Model{})
	assert.True(t, IsIgnoringTouch(&Model{}, baseIgnored...))
	assert.True(t, IsIgnoringTouch(&touchingTestUser{}, baseIgnored...))
	assert.True(t, IsIgnoringTouch(&touchingTestPost{}, baseIgnored...))
	assert.False(t, IsIgnoringTouch(&touchingTestTimestampsOnly{}, baseIgnored...))
}

func TestModelTypesOf_FlattensSliceAndVariadicForms(t *testing.T) {
	variadicTypes := ModelTypesOf(&touchingTestUser{}, &touchingTestPost{}, nil, "ignored")
	sliceTypes := ModelTypesOf([]any{&touchingTestUser{}, &touchingTestPost{}, &touchingTestUser{}})

	assert.Len(t, variadicTypes, 2)
	assert.Equal(t, variadicTypes, sliceTypes)
}

func TestIsIgnoringTouch_ModelEmbeddingAnUnexportedBaseIsTouchable(t *testing.T) {
	assert.False(t, IsIgnoringTouch(&touchingTestChildOfUnexportedBase{}))

	ignored := ModelTypesOf(&touchingTestUnexportedBase{})
	assert.True(t, IsIgnoringTouch(&touchingTestChildOfUnexportedBase{}, ignored...))
	assert.False(t, IsIgnoringTouch(&touchingTestChildOfUnexportedBase{}))
}

func TestIsIgnoringTouch_ConcurrentScopedCallsStayIsolated(t *testing.T) {
	var wg sync.WaitGroup
	userIgnored := ModelTypesOf(&touchingTestUser{})

	for i := 0; i < 32; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				assert.True(t, IsIgnoringTouch(&touchingTestUser{}, userIgnored...))
				assert.False(t, IsIgnoringTouch(&touchingTestPost{}, userIgnored...))
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				assert.False(t, IsIgnoringTouch(&touchingTestUser{}))
				assert.False(t, IsIgnoringTouch(&touchingTestPost{}))
			}
		}()
	}

	wg.Wait()
}
