package schema

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMorphKeyTypeConfiguration(t *testing.T) {
	t.Cleanup(MorphUsingInts)

	// Test initial state
	assert.Equal(t, MorphKeyTypeInt, GetDefaultMorphKeyType())

	// Test setting UUID
	SetDefaultMorphKeyType(MorphKeyTypeUuid)
	assert.Equal(t, MorphKeyTypeUuid, GetDefaultMorphKeyType())

	// Test setting ULID
	SetDefaultMorphKeyType(MorphKeyTypeUlid)
	assert.Equal(t, MorphKeyTypeUlid, GetDefaultMorphKeyType())

	// Test setting back to int
	SetDefaultMorphKeyType(MorphKeyTypeInt)
	assert.Equal(t, MorphKeyTypeInt, GetDefaultMorphKeyType())

	// Test convenience methods
	MorphUsingUuids()
	assert.Equal(t, MorphKeyTypeUuid, GetDefaultMorphKeyType())

	MorphUsingUlids()
	assert.Equal(t, MorphKeyTypeUlid, GetDefaultMorphKeyType())

	MorphUsingInts()
	assert.Equal(t, MorphKeyTypeInt, GetDefaultMorphKeyType())
}

func TestMorphKeyTypeConcurrency(t *testing.T) {
	t.Cleanup(MorphUsingInts)

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				switch (id + i) % 3 {
				case 0:
					MorphUsingUuids()
				case 1:
					MorphUsingUlids()
				default:
					MorphUsingInts()
				}
				got := GetDefaultMorphKeyType()
				assert.Contains(t, []MorphKeyType{MorphKeyTypeInt, MorphKeyTypeUuid, MorphKeyTypeUlid}, got)
			}
		}(worker)
	}
	wg.Wait()
}
