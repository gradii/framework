package str

import (
	"crypto/rand"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/gradii/framework/support/carbon"
)

const ulidAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var (
	uuidFactoryMu sync.RWMutex
	uuidFactory   func() string

	ulidFactoryMu sync.RWMutex
	ulidFactory   func() string
)

// Uuid generates a UUID (version 4), or invokes the custom factory installed by CreateUuidsUsing /
// CreateUuidsUsingSequence, mirroring Illuminate\Support\Str::uuid.
func Uuid() string {
	uuidFactoryMu.RLock()
	factory := uuidFactory
	uuidFactoryMu.RUnlock()
	if factory != nil {
		return factory()
	}

	return rawUuid()
}

// Uuid7 generates a time-ordered UUID (version 7), or invokes the custom factory installed by
// CreateUuidsUsing / CreateUuidsUsingSequence, mirroring Illuminate\Support\Str::uuid7.
func Uuid7() string {
	uuidFactoryMu.RLock()
	factory := uuidFactory
	uuidFactoryMu.RUnlock()
	if factory != nil {
		return factory()
	}

	return rawUuid7()
}

// CreateUuidsUsing sets a custom callable used by Uuid and Uuid7 to generate UUIDs. Passing nil
// restores normal UUID generation, mirroring Str::createUuidsUsing.
func CreateUuidsUsing(factory func() string) {
	uuidFactoryMu.Lock()
	uuidFactory = factory
	uuidFactoryMu.Unlock()
}

// CreateUuidsUsingSequence configures Uuid and Uuid7 to return items from sequence in order,
// falling back to whenMissing (or normal v4 UUID generation when omitted) once the sequence is
// exhausted, mirroring Str::createUuidsUsingSequence.
func CreateUuidsUsingSequence(sequence []string, whenMissing ...func() string) {
	items := append([]string(nil), sequence...)
	var fallback func() string
	if len(whenMissing) > 0 && whenMissing[0] != nil {
		fallback = whenMissing[0]
	}

	var index atomic.Uint64
	CreateUuidsUsing(func() string {
		pos := int(index.Add(1) - 1)
		if pos < len(items) {
			return items[pos]
		}
		if fallback != nil {
			return fallback()
		}

		return rawUuid()
	})
}

// CreateUuidsNormally clears any custom UUID factory installed by CreateUuidsUsing or
// CreateUuidsUsingSequence, mirroring Str::createUuidsNormally.
func CreateUuidsNormally() {
	CreateUuidsUsing(nil)
}

// Ulid generates a 26-character Crockford Base32 ULID, or invokes the custom factory installed by
// CreateUlidsUsing / CreateUlidsUsingSequence, mirroring Illuminate\Support\Str::ulid.
func Ulid() string {
	ulidFactoryMu.RLock()
	factory := ulidFactory
	ulidFactoryMu.RUnlock()
	if factory != nil {
		return factory()
	}

	return rawUlid()
}

// CreateUlidsUsing sets a custom callable used by Ulid to generate ULIDs. Passing nil restores
// normal ULID generation, mirroring Str::createUlidsUsing.
func CreateUlidsUsing(factory func() string) {
	ulidFactoryMu.Lock()
	ulidFactory = factory
	ulidFactoryMu.Unlock()
}

// CreateUlidsUsingSequence configures Ulid to return items from sequence in order, falling back to
// whenMissing (or normal ULID generation when omitted) once exhausted, mirroring
// Str::createUlidsUsingSequence.
func CreateUlidsUsingSequence(sequence []string, whenMissing ...func() string) {
	items := append([]string(nil), sequence...)
	var fallback func() string
	if len(whenMissing) > 0 && whenMissing[0] != nil {
		fallback = whenMissing[0]
	}

	var index atomic.Uint64
	CreateUlidsUsing(func() string {
		pos := int(index.Add(1) - 1)
		if pos < len(items) {
			return items[pos]
		}
		if fallback != nil {
			return fallback()
		}

		return rawUlid()
	})
}

// CreateUlidsNormally clears any custom ULID factory installed by CreateUlidsUsing or
// CreateUlidsUsingSequence, mirroring Str::createUlidsNormally.
func CreateUlidsNormally() {
	CreateUlidsUsing(nil)
}

func rawUuid() string {
	return uuid.NewString()
}

func rawUuid7() string {
	v7, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}

	return v7.String()
}

func rawUlid() string {
	var ms uint64
	if nowMs := carbon.Now().TimestampMilli(); nowMs > 0 {
		ms = uint64(nowMs)
	}

	var entropy [10]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		panic(err)
	}

	var encoded [26]byte
	encoded[0] = ulidAlphabet[(ms>>45)&0x1F]
	encoded[1] = ulidAlphabet[(ms>>40)&0x1F]
	encoded[2] = ulidAlphabet[(ms>>35)&0x1F]
	encoded[3] = ulidAlphabet[(ms>>30)&0x1F]
	encoded[4] = ulidAlphabet[(ms>>25)&0x1F]
	encoded[5] = ulidAlphabet[(ms>>20)&0x1F]
	encoded[6] = ulidAlphabet[(ms>>15)&0x1F]
	encoded[7] = ulidAlphabet[(ms>>10)&0x1F]
	encoded[8] = ulidAlphabet[(ms>>5)&0x1F]
	encoded[9] = ulidAlphabet[ms&0x1F]

	encoded[10] = ulidAlphabet[(entropy[0]>>3)&0x1F]
	encoded[11] = ulidAlphabet[((entropy[0]&0x07)<<2)|(entropy[1]>>6)]
	encoded[12] = ulidAlphabet[(entropy[1]>>1)&0x1F]
	encoded[13] = ulidAlphabet[((entropy[1]&0x01)<<4)|(entropy[2]>>4)]
	encoded[14] = ulidAlphabet[((entropy[2]&0x0F)<<1)|(entropy[3]>>7)]
	encoded[15] = ulidAlphabet[(entropy[3]>>2)&0x1F]
	encoded[16] = ulidAlphabet[((entropy[3]&0x03)<<3)|(entropy[4]>>5)]
	encoded[17] = ulidAlphabet[entropy[4]&0x1F]
	encoded[18] = ulidAlphabet[(entropy[5]>>3)&0x1F]
	encoded[19] = ulidAlphabet[((entropy[5]&0x07)<<2)|(entropy[6]>>6)]
	encoded[20] = ulidAlphabet[(entropy[6]>>1)&0x1F]
	encoded[21] = ulidAlphabet[((entropy[6]&0x01)<<4)|(entropy[7]>>4)]
	encoded[22] = ulidAlphabet[((entropy[7]&0x0F)<<1)|(entropy[8]>>7)]
	encoded[23] = ulidAlphabet[(entropy[8]>>2)&0x1F]
	encoded[24] = ulidAlphabet[((entropy[8]&0x03)<<3)|(entropy[9]>>5)]
	encoded[25] = ulidAlphabet[entropy[9]&0x1F]

	return string(encoded[:])
}
