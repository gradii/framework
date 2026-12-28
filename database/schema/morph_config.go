package schema

import "sync"

// MorphKeyType represents the type of key used for morph relationships
type MorphKeyType string

const (
	MorphKeyTypeInt  MorphKeyType = "int"
	MorphKeyTypeUuid MorphKeyType = "uuid"
	MorphKeyTypeUlid MorphKeyType = "ulid"
)

var (
	morphKeyTypeMu      sync.RWMutex
	defaultMorphKeyType = MorphKeyTypeInt
)

// SetDefaultMorphKeyType sets the default morph key type
func SetDefaultMorphKeyType(keyType MorphKeyType) {
	morphKeyTypeMu.Lock()
	defaultMorphKeyType = keyType
	morphKeyTypeMu.Unlock()
}

// GetDefaultMorphKeyType returns the current default morph key type
func GetDefaultMorphKeyType() MorphKeyType {
	morphKeyTypeMu.RLock()
	defer morphKeyTypeMu.RUnlock()
	return defaultMorphKeyType
}

// MorphUsingUuids sets the default morph key type to UUID
func MorphUsingUuids() {
	SetDefaultMorphKeyType(MorphKeyTypeUuid)
}

// MorphUsingUlids sets the default morph key type to ULID
func MorphUsingUlids() {
	SetDefaultMorphKeyType(MorphKeyTypeUlid)
}

// MorphUsingInts sets the default morph key type to int (default)
func MorphUsingInts() {
	SetDefaultMorphKeyType(MorphKeyTypeInt)
}
