package gorm

import (
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	dbcontract "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
	"github.com/gradii/framework/errors"
)

// setRelationFKOnChild is the FK-and-morph-type writer that SaveRelation calls before
// persistence. We test it directly because the stub dialector can't run the INSERT step.

func TestSetRelationFKOnChild_HasMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Books")
	assert.NoError(t, err)

	parent := &relUser{ID: 7}
	child := &relBook{Title: "x"}
	err = relations.SetRelationFKOnChild(q, relationInfoFromDescriptor(desc, nil, parent), parent, child)
	assert.NoError(t, err)
	assert.Equal(t, uint(7), child.UserID)
}

func TestSetRelationFKOnChild_MorphMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Houses")
	assert.NoError(t, err)

	parent := &relUser{ID: 9}
	child := &relHouse{Address: "x"}
	err = relations.SetRelationFKOnChild(q, relationInfoFromDescriptor(desc, nil, parent), parent, child)
	assert.NoError(t, err)
	assert.Equal(t, uint(9), child.HouseableID)
	assert.Equal(t, "rel_users", child.HouseableType)
}

func TestSetRelationFKOnChild_MorphOne(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Logo")
	assert.NoError(t, err)

	parent := &relUser{ID: 11}
	child := &relLogo{URL: "x"}
	err = relations.SetRelationFKOnChild(q, relationInfoFromDescriptor(desc, nil, parent), parent, child)
	assert.NoError(t, err)
	assert.Equal(t, uint(11), child.LogoableID)
	assert.Equal(t, "rel_users", child.LogoableType)
}

// SaveRelation guard / dispatch tests. These don't reach the INSERT step (they error / return
// early before persistence), so they're safe to run against the stub dialector.

func TestSaveRelation_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveRelation(relUser{ID: 1}, "Books", &relBook{})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSaveRelation_NilChild(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveRelation(&relUser{ID: 1}, "Books", nil)
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSaveRelation_UnsupportedKind_BelongsTo(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	err := q.SaveRelation(&relBook{}, "Author", &relUser{})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestSaveRelation_UnsupportedKind_HasManyThrough(t *testing.T) {
	q := newRelQueryWith(t, &relCountry{})
	err := q.SaveRelation(&relCountry{}, "Posts", &relPost{})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestSaveRelation_RelationNotFound(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveRelation(&relUser{}, "DoesNotExist", &relBook{})
	assert.True(t, errors.Is(err, errors.OrmRelationNotFound))
}

func TestSaveManyRelation_NonSlice(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveManyRelation(&relUser{ID: 1}, "Books", "not a slice")
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

// Sanity: *Query satisfies the helper signatures the Orm wrapper relies on, and the
// contractsorm.EngineQuery interface is still satisfied (the new methods don't break that contract).
var _ interface {
	SaveRelation(parent any, relation string, child any, recorded ...relations.PivotValue) error
	SaveManyRelation(parent any, relation string, children any, recorded ...relations.PivotValue) error
	AssociateRelation(parent any, relation string, owner any) error
	DissociateRelation(parent any, relation string) error
} = (*OrmBuilder)(nil)
var _ contractsorm.EngineQuery = (*OrmBuilder)(nil)

// --- Sync / Toggle / UpdateExistingPivot ----------------------------------

func TestSyncRelation_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.SyncRelation(relUser{}, "Roles", []any{1, 2})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSyncRelation_UnsupportedKind(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.SyncRelation(&relUser{ID: 1}, "Books", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestSyncWithoutDetachingRelation_UnsupportedKind(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.SyncWithoutDetachingRelation(&relUser{ID: 1}, "Books", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestToggleRelation_UnsupportedKind(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.ToggleRelation(&relUser{ID: 1}, "Books", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestUpdateExistingPivotRelation_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.UpdateExistingPivotRelation(relUser{}, "Roles", 1, map[string]any{"x": 1})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestUpdateExistingPivotRelation_UnsupportedKind(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.UpdateExistingPivotRelation(&relUser{ID: 1}, "Books", 1, map[string]any{"x": 1})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestUpdateExistingPivotRelation_EmptyAttrs_NoOp(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	rows, err := q.UpdateExistingPivotRelation(&relUser{ID: 1}, "Roles", 1, map[string]any{})
	assert.NoError(t, err)
	assert.Equal(t, int64(0), rows)
}

func TestBasePivotRow_Many2Many(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Roles")
	assert.NoError(t, err)

	row := relations.BasePivotRow(q.writeInfo(desc, &relUser{}), uint(7), uint(99), nil)
	assert.Equal(t, uint(7), row[desc.PivotParentRef.ForeignColumn])
	assert.Equal(t, uint(99), row[desc.PivotRelatedRef.ForeignColumn])
	_, hasMorphType := row[desc.MorphTypeColumn]
	assert.False(t, hasMorphType, "pure Many2Many must not include morph_type")
}

func TestBasePivotRow_MorphToMany_IncludesType(t *testing.T) {
	q := newRelQueryWith(t, &morphPost{})
	desc, err := relations.ResolveRelation(&morphPost{}, "Tags")
	assert.NoError(t, err)

	row := relations.BasePivotRow(q.writeInfo(desc, &morphPost{}), uint(3), uint(11), nil)
	assert.Equal(t, uint(3), row["taggable_id"])
	assert.Equal(t, "morph_posts", row["taggable_type"]) // table-name fallback
	assert.Equal(t, uint(11), row[desc.PivotRelatedRef.ForeignColumn])
}

func TestBasePivotRow_AttrsOverlay(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Roles")
	assert.NoError(t, err)

	row := relations.BasePivotRow(q.writeInfo(desc, &relUser{}), uint(7), uint(99), map[string]any{
		"priority": "high",
		"notes":    "x",
	})
	assert.Equal(t, "high", row["priority"])
	assert.Equal(t, "x", row["notes"])
	assert.Equal(t, uint(7), row[desc.PivotParentRef.ForeignColumn])
}

func TestAttachRelation_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.AttachRelation(relUser{}, "Roles", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestAttachRelation_UnsupportedKind_HasMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.AttachRelation(&relUser{ID: 1}, "Books", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestAttachRelation_EmptyIDs_NoOp(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.AttachRelation(&relUser{ID: 1}, "Roles", nil)
	assert.NoError(t, err)
}

func TestAttachWithPivotRelation_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.AttachWithPivotRelation(relUser{}, "Roles", map[any]map[string]any{1: {"priority": "high"}})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestAttachWithPivotRelation_EmptyMap_NoOp(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.AttachWithPivotRelation(&relUser{ID: 1}, "Roles", map[any]map[string]any{})
	assert.NoError(t, err)
}

func TestDetachRelation_UnsupportedKind_HasMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.DetachRelation(&relUser{ID: 1}, "Books", nil)
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestDetachRelation_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.DetachRelation(relUser{}, "Roles", nil)
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestMutateAssociate_BelongsTo_SetsFK(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	desc, err := relations.ResolveRelation(&relBook{}, "Author")
	assert.NoError(t, err)

	parent := &relBook{Title: "x", AuthorID: 0}
	owner := &relUser{ID: 42}
	err = relations.MutateAssociate(q, relationInfoFromDescriptor(desc, nil, parent), parent, owner, false)
	assert.NoError(t, err)
	assert.Equal(t, uint(42), parent.AuthorID)
}

func TestMutateDissociate_BelongsTo_ClearsFK(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	desc, err := relations.ResolveRelation(&relBook{}, "Author")
	assert.NoError(t, err)

	parent := &relBook{Title: "x", AuthorID: 99}
	err = relations.MutateDissociate(q, relationInfoFromDescriptor(desc, nil, parent), parent, false)
	assert.NoError(t, err)
	assert.Equal(t, uint(0), parent.AuthorID)
}

func TestAssociateRelation_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	err := q.AssociateRelation(relBook{}, "Author", &relUser{ID: 1})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

// A nil owner is Laravel's associate(null): the write's attribute effect is the dissociate one —
// foreign key and morph type cleared — so the call must get past the owner guard instead of being
// rejected as an invalid pointer. The stub dialector cannot execute the save the call ends with, so
// the guard's outcome is asserted here; the end-to-end clear-and-persist behaviour is covered by
// the morph_to corpus (TestMorphTo_AssociateMethodIgnoresNullValue).
func TestAssociateRelation_NilOwnerRoutesToDissociate(t *testing.T) {
	assert.True(t, relationOwnerIsNil(nil))
	assert.True(t, relationOwnerIsNil((*relUser)(nil)))
	assert.False(t, relationOwnerIsNil(&relUser{}))

	q := newRelQueryWith(t, &relBook{})
	err := q.AssociateRelation(&relBook{}, "Author", nil)
	assert.False(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestAssociateRelation_UnsupportedKind_HasMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.AssociateRelation(&relUser{}, "Books", &relBook{})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestDissociateRelation_UnsupportedKind_HasMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.DissociateRelation(&relUser{}, "Books")
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

// MorphTo Associate / Dissociate exercise the morph_type column path. Uses the morphImage
// fixture from relation_test.go.

func TestMutateAssociate_MorphTo_SetsFKAndType(t *testing.T) {
	q := newRelQueryWith(t, &morphImage{})
	desc, err := relations.ResolveRelation(&morphImage{}, "Imageable")
	assert.NoError(t, err)

	parent := &morphImage{}
	owner := &relUser{ID: 3, Name: "n"}
	err = relations.MutateAssociate(q, relationInfoFromDescriptor(desc, nil, parent), parent, owner, true)
	assert.NoError(t, err)
	assert.Equal(t, uint(3), parent.ImageableID)
	assert.Equal(t, "rel_users", parent.ImageableType) // table-name fallback when not registered
}

func TestMutateDissociate_MorphTo_ClearsFKAndType(t *testing.T) {
	q := newRelQueryWith(t, &morphImage{})
	desc, err := relations.ResolveRelation(&morphImage{}, "Imageable")
	assert.NoError(t, err)

	parent := &morphImage{ImageableID: 5, ImageableType: "post"}
	err = relations.MutateDissociate(q, relationInfoFromDescriptor(desc, nil, parent), parent, true)
	assert.NoError(t, err)
	assert.Equal(t, uint(0), parent.ImageableID)
	assert.Equal(t, "", parent.ImageableType)
}

// Phase A/B tests: HasOneOrMany and BelongsToMany convenience methods

func TestCreateRelation_UnsupportedKind_HasManyThrough(t *testing.T) {
	q := newRelQueryWith(t, &relCountry{})
	err := q.CreateRelation(&relCountry{ID: 1}, "Posts", &relPost{})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestCreateRelation_UnsupportedKind_BelongsTo(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	err := q.CreateRelation(&relBook{ID: 1}, "Author", &relUser{})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestFindOrNewRelation_UnsupportedKind_BelongsTo(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	var dest relUser
	err := q.FindOrNewRelation(&relBook{ID: 1}, "Author", uint(5), &dest)
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

// Through kinds joined the create-or-first family: Laravel routes them through
// HasOneOrManyThrough's own firstOrNew/firstOrCreate/createOrFirst/updateOrCreate, so the dispatch
// no longer rejects them before the joined read. The stub dialector cannot execute that read, so
// the test asserts the call moves past the kind gate; the end-to-end behaviour is covered by
// tests/database/orm_relation/has_many_through_create_or_first.
func TestFirstOrNewRelation_ThroughKindIsDispatched(t *testing.T) {
	q := newRelQueryWith(t, &relCountry{})
	var dest relPost
	err := q.FirstOrNewRelation(&relCountry{ID: 1}, "Posts", map[string]any{"title": "x"}, nil, &dest)
	assert.False(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestFirstOrCreateRelation_UnsupportedKind_BelongsTo(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	var dest relUser
	err := q.FirstOrCreateRelation(&relBook{ID: 1}, "Author", map[string]any{"name": "x"}, nil, &dest)
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

// Through kinds joined the create-or-first family (see TestFirstOrNewRelation_ThroughKindIsDispatched):
// updateOrCreate dispatches into the found-or-create flow over the joined read instead of being
// refused. The stub dialector cannot execute that read; the end-to-end behaviour is covered by
// tests/database/orm_relation/has_many_through_create_or_first.
func TestUpdateOrCreateRelation_ThroughKindIsDispatched(t *testing.T) {
	q := newRelQueryWith(t, &relCountry{})
	var dest relPost
	err := q.UpdateOrCreateRelation(&relCountry{ID: 1}, "Posts", map[string]any{"title": "x"}, map[string]any{"content": "y"}, &dest)
	assert.False(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

// Phase C tests: PivotTimestamps

func TestBasePivotRow_Timestamps_IncludesCreatedUpdatedAt(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Roles")
	assert.NoError(t, err)

	// Enable timestamps by setting the resolved column names directly.
	desc.PivotCreatedAtColumn = "created_at"
	desc.PivotUpdatedAtColumn = "updated_at"

	row := relations.BasePivotRow(q.writeInfo(desc, &relUser{}), uint(7), uint(99), nil)
	assert.Equal(t, uint(7), row[desc.PivotParentRef.ForeignColumn])
	assert.Equal(t, uint(99), row[desc.PivotRelatedRef.ForeignColumn])

	_, hasCreatedAt := row["created_at"]
	assert.True(t, hasCreatedAt, "pivot row must include created_at when desc.pivotCreatedAtColumn is set")

	_, hasUpdatedAt := row["updated_at"]
	assert.True(t, hasUpdatedAt, "pivot row must include updated_at when desc.pivotUpdatedAtColumn is set")
}

func TestBasePivotRow_Timestamps_AttrsCanOverride(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Roles")
	assert.NoError(t, err)

	desc.PivotCreatedAtColumn = "created_at"
	desc.PivotUpdatedAtColumn = "updated_at"

	customTime := "2024-01-01 00:00:00"
	row := relations.BasePivotRow(q.writeInfo(desc, &relUser{}), uint(7), uint(99), map[string]any{
		"created_at": customTime,
	})

	assert.Equal(t, customTime, row["created_at"], "caller-supplied attrs must override timestamp")
	_, hasUpdatedAt := row["updated_at"]
	assert.True(t, hasUpdatedAt, "updated_at should still be set")
}

func TestBasePivotRow_NoTimestamps_OmitsBoth(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Roles")
	assert.NoError(t, err)

	// Empty resolved columns mean "don't auto-stamp".
	row := relations.BasePivotRow(q.writeInfo(desc, &relUser{}), uint(7), uint(99), nil)
	_, hasCreatedAt := row["created_at"]
	_, hasUpdatedAt := row["updated_at"]
	assert.False(t, hasCreatedAt)
	assert.False(t, hasUpdatedAt)
}

func TestBasePivotRow_OnlyUpdatedAt_OmitsCreatedAt(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	desc, err := relations.ResolveRelation(&relUser{}, "Roles")
	assert.NoError(t, err)

	// Pivot struct may declare only UpdatedAt (e.g. ledger-style writes); only stamp updated_at.
	desc.PivotUpdatedAtColumn = "updated_at"

	row := relations.BasePivotRow(q.writeInfo(desc, &relUser{}), uint(7), uint(99), nil)
	_, hasCreatedAt := row["created_at"]
	_, hasUpdatedAt := row["updated_at"]
	assert.False(t, hasCreatedAt)
	assert.True(t, hasUpdatedAt)
}

// Phase G tests: SyncWithPivot / SyncWithPivotValues / ToggleWithPivot

func TestSyncRelationWithPivot_UnsupportedKind_HasMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.SyncRelationWithPivot(&relUser{ID: 1}, "Books", map[any]map[string]any{uint(1): {"priority": "high"}})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestSyncRelationWithPivotValues_UnsupportedKind_BelongsTo(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	_, err := q.SyncRelationWithPivotValues(&relBook{ID: 1}, "Author", []any{uint(1)}, map[string]any{"priority": "high"})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestSyncWithoutDetachingRelationWithPivot_UnsupportedKind_HasMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.SyncWithoutDetachingRelationWithPivot(&relUser{ID: 1}, "Books", map[any]map[string]any{uint(1): {"priority": "high"}})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestToggleRelationWithPivot_UnsupportedKind_HasMany(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.ToggleRelationWithPivot(&relUser{ID: 1}, "Books", map[any]map[string]any{uint(1): {"priority": "high"}})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

// Phase H tests: relations.CastKey — normalises SyncResult ids back to the related model's PK type.

func TestCastKey(t *testing.T) {
	uintT := reflect.TypeFor[uint]()
	intT := reflect.TypeFor[int]()
	int64T := reflect.TypeFor[int64]()
	stringT := reflect.TypeFor[string]()
	float64T := reflect.TypeFor[float64]()

	cases := []struct {
		name string
		in   any
		t    reflect.Type
		want any
	}{
		{"nil value passthrough", nil, uintT, nil},
		{"nil type passthrough", uint(7), nil, uint(7)},
		{"same-type passthrough", uint(7), uintT, uint(7)},
		{"int -> uint", int(7), uintT, uint(7)},
		{"int64 -> uint (gorm scan typical)", int64(42), uintT, uint(42)},
		{"uint -> int", uint(7), intT, int(7)},
		{"uint -> int64", uint(7), int64T, int64(7)},
		{"float -> int", float64(3), intT, int(3)},
		{"string numeric -> uint", "42", uintT, uint(42)},
		{"string numeric -> int (negative)", "-7", intT, int(-7)},
		{"string numeric -> float", "3.14", float64T, float64(3.14)},
		{"int -> string (decimal, not Unicode)", int(65), stringT, "65"},
		{"uint -> string", uint(99), stringT, "99"},
		{"float -> string", float64(3.14), stringT, "3.14"},
		{"[]byte -> string", []byte("abc"), stringT, "abc"},
		{"non-numeric string -> uint passthrough", "abc", uintT, "abc"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := relations.CastKey(tt.in, tt.t)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCastKeys(t *testing.T) {
	uintT := reflect.TypeFor[uint]()

	t.Run("nil slice passthrough", func(t *testing.T) {
		assert.Nil(t, relations.CastKeys(nil, uintT))
	})
	t.Run("empty slice", func(t *testing.T) {
		assert.Equal(t, []any{}, relations.CastKeys([]any{}, uintT))
	})
	t.Run("mixed input types -> uniform uint", func(t *testing.T) {
		got := relations.CastKeys([]any{int(1), int64(2), "3", uint(4)}, uintT)
		assert.Equal(t, []any{uint(1), uint(2), uint(3), uint(4)}, got)
	})
	t.Run("nil keyType leaves values untouched", func(t *testing.T) {
		got := relations.CastKeys([]any{int(1), "2"}, nil)
		assert.Equal(t, []any{int(1), "2"}, got)
	})
}

// relatedKeyType wiring: descriptor must carry the related model's PK type so castKey can use it.
func TestDescriptor_RelatedKeyType_Many2Many(t *testing.T) {
	desc, err := relations.ResolveRelation(&relUser{}, "Roles")
	assert.NoError(t, err)
	assert.Equal(t, reflect.TypeFor[uint](), desc.RelatedKeyType)
}

func TestDescriptor_RelatedKeyType_MorphToMany(t *testing.T) {
	desc, err := relations.ResolveRelation(&morphPost{}, "Tags")
	assert.NoError(t, err)
	assert.Equal(t, reflect.TypeFor[uint](), desc.RelatedKeyType)
}

// Pivot timestamp resolution tests — exercise the priority order between Pivot struct
// autoCreateTime/autoUpdateTime tags, CreatedAt/UpdatedAt convention, and the relation-level
// PivotTimestamps fallback.

type tsTaggedPivot struct {
	UserID  uint      `gorm:"column:user_id"`
	RoleID  uint      `gorm:"column:role_id"`
	Stamped time.Time `gorm:"autoCreateTime"`
	Edited  time.Time `gorm:"autoUpdateTime"`
}

func (tsTaggedPivot) TableName() string { return "ts_tagged_pivots" }

type tsTaggedRole struct {
	ID    uint
	Name  string
	Pivot tsTaggedPivot `gorm:"-"`
}

func (tsTaggedRole) TableName() string { return "ts_tagged_roles" }

type tsConventionPivot struct {
	UserID    uint `gorm:"column:user_id"`
	RoleID    uint `gorm:"column:role_id"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (tsConventionPivot) TableName() string { return "ts_convention_pivots" }

type tsConventionRole struct {
	ID    uint
	Name  string
	Pivot tsConventionPivot `gorm:"-"`
}

func (tsConventionRole) TableName() string { return "ts_convention_roles" }

type tsCreatedOnlyPivot struct {
	UserID    uint `gorm:"column:user_id"`
	RoleID    uint `gorm:"column:role_id"`
	CreatedAt time.Time
}

func (tsCreatedOnlyPivot) TableName() string { return "ts_created_only_pivots" }

type tsCreatedOnlyRole struct {
	ID    uint
	Pivot tsCreatedOnlyPivot `gorm:"-"`
}

func (tsCreatedOnlyRole) TableName() string { return "ts_created_only_roles" }

type tsCustomColumnPivot struct {
	UserID  uint      `gorm:"column:user_id"`
	RoleID  uint      `gorm:"column:role_id"`
	Stamped time.Time `gorm:"autoCreateTime;column:made_on"`
	Edited  time.Time `gorm:"autoUpdateTime;column:edited_at"`
}

func (tsCustomColumnPivot) TableName() string { return "ts_custom_column_pivots" }

type tsCustomColumnRole struct {
	ID    uint
	Pivot tsCustomColumnPivot `gorm:"-"`
}

func (tsCustomColumnRole) TableName() string { return "ts_custom_column_roles" }

// tsParentUser is a relation parent declaring custom timestamp columns — the Go form of a model
// class overriding CREATED_AT / UPDATED_AT, the columns the PivotTimestamps fallback resolves
// (Laravel's bare withTimestamps()).
type tsParentUser struct {
	ID        uint      `gorm:"column:id;primaryKey"`
	CreatedAt time.Time `gorm:"autoCreateTime;column:user_created_at"`
	UpdatedAt time.Time `gorm:"autoUpdateTime;column:user_updated_at"`
}

func (tsParentUser) TableName() string { return "ts_parent_users" }

func TestResolvePivotTimestamps_AutoCreateTimeTag(t *testing.T) {
	created, updated, err := relations.ResolvePivotTimestamps(&relUser{}, &tsTaggedRole{}, "Pivot", false)
	assert.NoError(t, err)
	assert.Equal(t, "stamped", created)
	assert.Equal(t, "edited", updated)
}

func TestResolvePivotTimestamps_Convention(t *testing.T) {
	created, updated, err := relations.ResolvePivotTimestamps(&relUser{}, &tsConventionRole{}, "Pivot", false)
	assert.NoError(t, err)
	assert.Equal(t, "created_at", created)
	assert.Equal(t, "updated_at", updated)
}

func TestResolvePivotTimestamps_OnlyCreatedAt(t *testing.T) {
	created, updated, err := relations.ResolvePivotTimestamps(&relUser{}, &tsCreatedOnlyRole{}, "Pivot", false)
	assert.NoError(t, err)
	assert.Equal(t, "created_at", created)
	assert.Equal(t, "", updated, "no UpdatedAt field means don't auto-stamp on update")
}

func TestResolvePivotTimestamps_CustomColumnTag(t *testing.T) {
	created, updated, err := relations.ResolvePivotTimestamps(&relUser{}, &tsCustomColumnRole{}, "Pivot", false)
	assert.NoError(t, err)
	assert.Equal(t, "made_on", created)
	assert.Equal(t, "edited_at", updated)
}

func TestResolvePivotTimestamps_NoStruct_FallbackEnabled(t *testing.T) {
	// roleWithoutPivot has no Pivot field — falls through to PivotTimestamps. relUser declares no
	// timestamp fields, so the fallback resolves Laravel's static::CREATED_AT / static::UPDATED_AT
	// defaults.
	created, updated, err := relations.ResolvePivotTimestamps(&relUser{}, &roleWithoutPivot{}, "Pivot", true)
	assert.NoError(t, err)
	assert.Equal(t, "created_at", created)
	assert.Equal(t, "updated_at", updated)
}

func TestResolvePivotTimestamps_NoStruct_FallbackDisabled(t *testing.T) {
	created, updated, err := relations.ResolvePivotTimestamps(&relUser{}, &roleWithoutPivot{}, "Pivot", false)
	assert.NoError(t, err)
	assert.Equal(t, "", created)
	assert.Equal(t, "", updated)
}

func TestResolvePivotTimestamps_StructHasOneCol_FallbackFillsOther(t *testing.T) {
	// Struct provides only CreatedAt; PivotTimestamps: true fills the updated side from the
	// parent — relUser declares none, so Laravel's UPDATED_AT default.
	created, updated, err := relations.ResolvePivotTimestamps(&relUser{}, &tsCreatedOnlyRole{}, "Pivot", true)
	assert.NoError(t, err)
	assert.Equal(t, "created_at", created, "struct-provided column wins")
	assert.Equal(t, "updated_at", updated, "fallback fills the column the struct didn't provide")
}

// relations.SyncResultChanged is the pure function SyncCore / SyncCoreWithPivot use to decide
// whether to call TouchIfTouching. Test all branches.

func TestSyncResultChanged_AllEmpty(t *testing.T) {
	out := &dbcontract.SyncResult{}
	assert.False(t, relations.SyncResultChanged(out))
}

func TestSyncResultChanged_HasAttached(t *testing.T) {
	out := &dbcontract.SyncResult{Attached: []any{1}}
	assert.True(t, relations.SyncResultChanged(out))
}

func TestSyncResultChanged_HasDetached(t *testing.T) {
	out := &dbcontract.SyncResult{Detached: []any{2}}
	assert.True(t, relations.SyncResultChanged(out))
}

func TestSyncResultChanged_HasUpdated(t *testing.T) {
	out := &dbcontract.SyncResult{Updated: []any{3}}
	assert.True(t, relations.SyncResultChanged(out))
}

func TestSyncResultChanged_AllPopulated(t *testing.T) {
	out := &dbcontract.SyncResult{Attached: []any{1}, Detached: []any{2}, Updated: []any{3}}
	assert.True(t, relations.SyncResultChanged(out))
}

// applyAttrMap overlays an attrs map onto a target struct via GORM's schema. Tests cover the
// happy path, the early-return for empty attrs, and the silent skip for unknown columns.

func TestApplyAttrMap_EmptyAttrs_NoOp(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	dest := &relUser{ID: 5}
	err := relations.ApplyAttrMap(q, dest, nil)
	assert.NoError(t, err)
	assert.Equal(t, uint(5), dest.ID, "dest unchanged")
}

func TestApplyAttrMap_EmptyMap_NoOp(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	dest := &relUser{ID: 5}
	err := relations.ApplyAttrMap(q, dest, map[string]any{})
	assert.NoError(t, err)
	assert.Equal(t, uint(5), dest.ID, "dest unchanged")
}

func TestApplyAttrMap_UnknownColumn_Skipped(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	dest := &relUser{ID: 5}
	// "no_such_column" doesn't map to any field — applyAttrMap silently skips.
	err := relations.ApplyAttrMap(q, dest, map[string]any{"no_such_column": "x"})
	assert.NoError(t, err)
	assert.Equal(t, uint(5), dest.ID, "dest unchanged")
}

// CreateRelation additional coverage for Many2Many path

// FindOrNewRelation additional coverage

// FirstOrCreateRelation additional coverage for Many2Many path

func TestKindName_AllKinds(t *testing.T) {
	assert.Equal(t, "hasOne", kindName(relKindHasOne))
	assert.Equal(t, "hasMany", kindName(relKindHasMany))
	assert.Equal(t, "belongsTo", kindName(relKindBelongsTo))
	assert.Equal(t, "many2Many", kindName(relKindMany2Many))
	assert.Equal(t, "morphOne", kindName(relKindMorphOne))
	assert.Equal(t, "morphMany", kindName(relKindMorphMany))
	assert.Equal(t, "morphTo", kindName(relKindMorphTo))
	assert.Equal(t, "morphToMany", kindName(relKindMorphToMany))
	assert.Equal(t, "hasOneThrough", kindName(relKindHasOneThrough))
	assert.Equal(t, "hasManyThrough", kindName(relKindHasManyThrough))
	assert.Equal(t, "kind=999", kindName(999))
}

// SaveRelationWithPivot coverage

func TestSaveRelationWithPivot_UnsupportedKind_BelongsTo(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	err := q.SaveRelationWithPivot(&relBook{ID: 1}, "Author", &relUser{}, nil)
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestSaveRelationWithPivot_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveRelationWithPivot(relUser{}, "Roles", &relRole{}, nil)
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSaveRelationWithPivot_NilChild(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveRelationWithPivot(&relUser{ID: 1}, "Roles", nil, nil)
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

// SaveManyRelationWithPivot coverage

func TestSaveManyRelationWithPivot_NonSlice(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveManyRelationWithPivot(&relUser{ID: 1}, "Roles", "not a slice", nil)
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestSaveManyRelationWithPivot_InvalidElement(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	// Slice of non-struct/non-pointer elements
	err := q.SaveManyRelationWithPivot(&relUser{ID: 1}, "Roles", []int{1, 2, 3}, nil)
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

// CreateManyRelation coverage

func TestCreateManyRelation_NonSlice(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.CreateManyRelation(&relUser{ID: 1}, "Books", "not a slice")
	assert.True(t, errors.Is(err, errors.OrmRelationUnsupported))
}

// Additional error path coverage

// TestPivotInsertStatementCarriesEveryColumnARowHolds pins that a pivot insert gives every row the
// union of its columns. Per-id pivot attributes (AttachWithPivotRelation, and sync's attach map) let one
// row carry a column another does not; keying the statement off the first row would drop the later
// column and lose its value.
func TestPivotInsertStatementCarriesEveryColumnARowHolds(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})

	statement, bindings, err := q.pivotTableQuery("rel_user_roles").pivotInsertStatement([]map[string]any{
		{"user_id": 1, "role_id": 1},
		{"user_id": 1, "role_id": 2, "priority": "high"},
	})
	assert.NoError(t, err)
	assert.Equal(t, `insert into "rel_user_roles" ("priority", "role_id", "user_id") values (?, ?, ?), (?, ?, ?)`, statement)
	assert.Equal(t, []any{nil, 1, 1, "high", 2, 1}, bindings)
}

// --- the BtM trio dispatch (D1) ------------------------------------------------------------

// The m2m leaf forwards (database/gorm/relations/belongs_to_many.go:17/:21/:33 -> the write shells)
// must reach the shells' m2m branches: before the D1 repair FindOrNew/FirstOrNew/CreateOrFirst on
// a Many2Many relation stopped at OrmRelationKindNotSupported before doing anything (Laravel's
// BelongsToMany.php:621/:637/:681 has no such gate). The stub harness has no connection
// (stubWriter returns nil), so each call now fails later, in the pool lookup; the assertion is
// that the failure is the missing connection, not the kind gate.
func TestFindOrNewRelation_Many2Many_Dispatches(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.FindOrNewRelation(&relUser{ID: 7}, "Roles", uint(1), &relRole{})
	assert.True(t, errors.Is(err, errors.DatabaseConnectionIsNil), "want the pool error, got %v", err)
}

func TestFirstOrNewRelation_Many2Many_Dispatches(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.FirstOrNewRelation(&relUser{ID: 7}, "Roles", map[string]any{"name": "admin"}, nil, &relRole{})
	assert.True(t, errors.Is(err, errors.DatabaseConnectionIsNil), "want the pool error, got %v", err)
}

func TestFirstOrCreateRelation_Many2Many_Dispatches(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.FirstOrCreateRelation(&relUser{ID: 7}, "Roles", map[string]any{"name": "admin"}, nil, &relRole{})
	assert.True(t, errors.Is(err, errors.DatabaseConnectionIsNil), "want the pool error, got %v", err)
}

func TestCreateOrFirstRelation_Many2Many_Dispatches(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.CreateOrFirstRelation(&relUser{ID: 7}, "Roles", map[string]any{"name": "admin"}, nil, &relRole{})
	assert.True(t, errors.Is(err, errors.DatabaseConnectionIsNil), "want the pool error, got %v", err)
}

// --- quiet and OrFail write families -----------------------------------------

// The quiet shells delegate to their base shells on an event-suppressed session, so the base
// guards still gate them (the same sentinels the base tests assert); the OrFail shells validate
// the parent before the transaction opens, so their guard paths are testable without a writer.

func TestSaveRelationQuietly_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveRelationQuietly(relUser{ID: 1}, "Books", &relBook{})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSaveRelationQuietly_NilChild(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveRelationQuietly(&relUser{ID: 1}, "Books", nil)
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSaveRelationQuietly_UnsupportedKind_BelongsTo(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	err := q.SaveRelationQuietly(&relBook{}, "Author", &relUser{})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestSaveManyRelationQuietly_NonSlice(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.SaveManyRelationQuietly(&relUser{ID: 1}, "Books", "not a slice")
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestCreateRelationQuietly_UnsupportedKind_HasManyThrough(t *testing.T) {
	q := newRelQueryWith(t, &relCountry{})
	err := q.CreateRelationQuietly(&relCountry{ID: 1}, "Posts", &relPost{})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestCreateRelationQuietly_UnsupportedKind_BelongsTo(t *testing.T) {
	q := newRelQueryWith(t, &relBook{})
	err := q.CreateRelationQuietly(&relBook{ID: 1}, "Author", &relUser{})
	assert.True(t, errors.Is(err, errors.OrmRelationKindNotSupported))
}

func TestCreateManyRelationQuietly_NonSlice(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.CreateManyRelationQuietly(&relUser{ID: 1}, "Books", "not a slice")
	assert.True(t, errors.Is(err, errors.OrmRelationUnsupported))
}

func TestAttachRelationOrFail_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.AttachRelationOrFail(relUser{}, "Roles", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestDetachRelationOrFail_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.DetachRelationOrFail(relUser{}, "Roles", nil)
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSyncRelationOrFail_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.SyncRelationOrFail(relUser{}, "Roles", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSyncWithoutDetachingRelationOrFail_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.SyncWithoutDetachingRelationOrFail(relUser{}, "Roles", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestSyncRelationWithPivotValuesOrFail_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.SyncRelationWithPivotValuesOrFail(relUser{}, "Roles", []any{1}, map[string]any{"priority": "high"})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestToggleRelationOrFail_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.ToggleRelationOrFail(relUser{}, "Roles", []any{1})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

func TestUpdateExistingPivotRelationOrFail_NotPointerParent(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	_, err := q.UpdateExistingPivotRelationOrFail(relUser{}, "Roles", 1, map[string]any{"priority": "high"})
	assert.True(t, errors.Is(err, errors.OrmRelationParentNotPointer))
}

// Compile assertion: *OrmBuilder carries the quiet / OrFail shells the object layer forwards to
// (the relations.Builder widening for the write families).
var _ interface {
	SaveRelationQuietly(parent any, relation string, child any, recorded ...relations.PivotValue) error
	SaveManyRelationQuietly(parent any, relation string, children any, recorded ...relations.PivotValue) error
	CreateRelationQuietly(parent any, relation string, dest any) error
	CreateManyRelationQuietly(parent any, relation string, dests any) error
	AttachRelationOrFail(parent any, relation string, ids []any, recorded ...relations.PivotValue) error
	DetachRelationOrFail(parent any, relation string, ids []any) (int64, error)
	SyncRelationOrFail(parent any, relation string, ids []any, recorded ...relations.PivotValue) (*dbcontract.SyncResult, error)
	SyncWithoutDetachingRelationOrFail(parent any, relation string, ids []any, recorded ...relations.PivotValue) (*dbcontract.SyncResult, error)
	SyncRelationWithPivotValuesOrFail(parent any, relation string, ids []any, pivotValues map[string]any, recorded ...relations.PivotValue) (*dbcontract.SyncResult, error)
	ToggleRelationOrFail(parent any, relation string, ids []any, recorded ...relations.PivotValue) (*dbcontract.SyncResult, error)
	UpdateExistingPivotRelationOrFail(parent any, relation string, id any, attrs map[string]any) (int64, error)
} = (*OrmBuilder)(nil)

// UpdateOrCreateRelation's Many2Many arm is Laravel's BelongsToMany::updateOrCreate — firstOrCreate's
// three-level search (firstOrCreateMany2Many) plus the conditional fill/save — so it must reach that
// search, whose first read is the pivot-joined relation read: with no connection the call fails in
// the pool lookup, not at a kind gate (a gate is what the pre-D1 shells had, BelongsToMany.php:707
// has none).
func TestUpdateOrCreateRelation_Many2Many_Dispatches(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	err := q.UpdateOrCreateRelation(&relUser{ID: 7}, "Roles", map[string]any{"name": "admin"}, map[string]any{"name": "root"}, &relRole{})
	assert.True(t, errors.Is(err, errors.DatabaseConnectionIsNil), "want the pool error, got %v", err)
}

func TestResolvePivotTimestamps_FallbackResolvesParentColumns(t *testing.T) {
	// Bare withTimestamps(): the parent model's timestamp columns, custom names included (oracle
	// v12.55.1, executed, /tmp/btm-pivot-ts-write-probe.php: bare withTimestamps() attaches
	// 'user_created_at, user_updated_at').
	created, updated, err := relations.ResolvePivotTimestamps(&tsParentUser{}, &roleWithoutPivot{}, "Pivot", true)
	assert.NoError(t, err)
	assert.Equal(t, "user_created_at", created)
	assert.Equal(t, "user_updated_at", updated)

	// A pivot struct naming one side keeps it; the fallback fills the other from the parent
	// (Laravel's withTimestamps('pivot_created_at') — the mixed oracle D).
	created, updated, err = relations.ResolvePivotTimestamps(&tsParentUser{}, &tsCreatedOnlyRole{}, "Pivot", true)
	assert.NoError(t, err)
	assert.Equal(t, "created_at", created, "struct-provided column wins")
	assert.Equal(t, "user_updated_at", updated, "fallback fills the column the struct didn't provide from the parent")
}
