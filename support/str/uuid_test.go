package str

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUuidAndUuid7Generation(t *testing.T) {
	t.Cleanup(CreateUuidsNormally)
	CreateUuidsNormally()

	v4 := Uuid()
	assert.True(t, Of(v4).IsUuid())
	assert.Equal(t, byte('4'), v4[14])

	v7 := Uuid7()
	assert.True(t, Of(v7).IsUuid())
	assert.Equal(t, byte('7'), v7[14])
	assert.NotEqual(t, v4, v7)
}

func TestCreateUuidsUsingSequenceAndFallback(t *testing.T) {
	t.Cleanup(CreateUuidsNormally)

	seq := []string{
		"00000000-0000-7000-0000-000000000000",
		"11111111-0000-7000-0000-000000000000",
	}
	CreateUuidsUsingSequence(seq)
	// Mutating the caller's slice afterwards must not affect the registered sequence.
	seq[0] = "mutated"

	assert.Equal(t, "00000000-0000-7000-0000-000000000000", Uuid7())
	assert.Equal(t, "11111111-0000-7000-0000-000000000000", Uuid())

	exhausted := Uuid7()
	assert.True(t, Of(exhausted).IsUuid())
	assert.NotEqual(t, "00000000-0000-7000-0000-000000000000", exhausted)

	CreateUuidsUsingSequence([]string{"aaaaaaaa-0000-7000-0000-000000000000"}, func() string {
		return "ffffffff-ffff-7fff-ffff-ffffffffffff"
	})
	assert.Equal(t, "aaaaaaaa-0000-7000-0000-000000000000", Uuid7())
	assert.Equal(t, "ffffffff-ffff-7fff-ffff-ffffffffffff", Uuid7())

	CreateUuidsNormally()
	normal := Uuid7()
	assert.True(t, Of(normal).IsUuid())
	assert.NotEqual(t, "ffffffff-ffff-7fff-ffff-ffffffffffff", normal)
}

func TestUlidAndSequence(t *testing.T) {
	t.Cleanup(CreateUlidsNormally)
	CreateUlidsNormally()

	u1 := Ulid()
	u2 := Ulid()
	require.Len(t, u1, 26)
	assert.True(t, Of(u1).IsUlid())
	assert.True(t, Of(u2).IsUlid())
	assert.NotEqual(t, u1, u2)

	CreateUlidsUsingSequence([]string{"01ARZ3NDEKTSV4RRFFQ69G5FAV"})
	assert.Equal(t, "01ARZ3NDEKTSV4RRFFQ69G5FAV", Ulid())
	after := Ulid()
	assert.True(t, Of(after).IsUlid())
	assert.NotEqual(t, "01ARZ3NDEKTSV4RRFFQ69G5FAV", after)
}

func TestUuidAndUlidConcurrentSafety(t *testing.T) {
	t.Cleanup(func() {
		CreateUuidsNormally()
		CreateUlidsNormally()
	})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if id%4 == 0 {
				CreateUuidsUsingSequence([]string{"00000000-0000-7000-0000-000000000000"})
				CreateUlidsUsingSequence([]string{"01ARZ3NDEKTSV4RRFFQ69G5FAV"})
			}
			assert.NotEmpty(t, Uuid())
			assert.NotEmpty(t, Uuid7())
			assert.NotEmpty(t, Ulid())
			if id%5 == 0 {
				CreateUuidsNormally()
				CreateUlidsNormally()
			}
		}(i)
	}
	wg.Wait()
}
