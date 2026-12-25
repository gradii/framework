package relations_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/errors"
)

// ---------------------------------------------------------------------------
// Fixtures for H1 & H2 relation tests
// ---------------------------------------------------------------------------

type drRelThroughCountry struct {
	ID uint `gorm:"column:id;primaryKey"`
}

func (drRelThroughCountry) TableName() string { return "dr_countries" }

func (drRelThroughCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"FeaturedPost": contractsorm.HasOneThrough{
			Related:        &drRelThroughPost{},
			Through:        &drRelThroughUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
	}
}

type drRelThroughUser struct {
	ID        uint `gorm:"column:id;primaryKey"`
	CountryID uint `gorm:"column:country_id"`
}

func (drRelThroughUser) TableName() string { return "dr_through_users" }

type drRelThroughPost struct {
	ID     uint   `gorm:"column:id;primaryKey"`
	UserID uint   `gorm:"column:user_id"`
	Title  string `gorm:"column:title"`
}

func (drRelThroughPost) TableName() string { return "dr_through_posts" }

// ---------------------------------------------------------------------------
// H1: MorphTo[R] Polymorphic Re-Association (Associate) & Dissociate
// ---------------------------------------------------------------------------

type typedRelationValidator interface {
	ValidateTypedRelation(allowedKinds []contractsorm.RelationKind, expectedLabel string, targetType reflect.Type) (contractsorm.RelationQuery, bool)
}

func validateRelForTest(t *testing.T, rel contractsorm.RelationQuery, allowedKinds []contractsorm.RelationKind, expectedLabel string, targetType reflect.Type) (contractsorm.RelationQuery, bool) {
	t.Helper()
	v, ok := rel.(typedRelationValidator)
	require.True(t, ok, "RelationQuery %T must implement ValidateTypedRelation", rel)
	return v.ValidateTypedRelation(allowedKinds, expectedLabel, targetType)
}

func relBuilderErrForTest(t *testing.T, rel contractsorm.RelationQuery) error {
	t.Helper()
	eb, ok := rel.(interface{ BuilderErr() error })
	require.True(t, ok, "RelationQuery %T must implement BuilderErr", rel)
	return eb.BuilderErr()
}

func TestDeepReview_H1_MorphToPolymorphicReAssociationAndDissociate(t *testing.T) {
	registerMorphTargets(t)

	t.Run("ValidateTypedRelation enforces struct check first, then kind check, and preserves WrapBase errors", func(t *testing.T) {
		builder, _ := newRelationTestBuilder(t)

		// Even when parent carries an unknown morph type, non-struct targetType returns OrmQueryTypeMustBeStruct.
		unknownChild := &morphToChild{ID: 1, ImageableType: "unregistered_type", ImageableID: 9}
		relUnknown := builder.Related(unknownChild, "Imageable")

		invalidTypeRel, ok := validateRelForTest(t, relUnknown, []contractsorm.RelationKind{contractsorm.KindMorphTo}, "MorphTo", reflect.TypeFor[int]())
		assert.False(t, ok)
		assert.ErrorIs(t, relBuilderErrForTest(t, invalidTypeRel), errors.OrmQueryTypeMustBeStruct)

		// Even when parent carries an unknown morph type, wrong allowedKinds returns OrmRelationKindMismatch.
		wrongKindRel, ok := validateRelForTest(t, relUnknown, []contractsorm.RelationKind{contractsorm.KindHasMany}, "HasMany", reflect.TypeFor[morphToAuthor]())
		assert.False(t, ok)
		assert.ErrorIs(t, relBuilderErrForTest(t, wrongKindRel), errors.OrmRelationKindMismatch)

		// Unknown relation name (WrapBase) preserves OrmRelationNotFound instead of misreporting KindHasOne mismatch.
		missingRel := builder.Related(unknownChild, "NoSuchRelation")
		validatedMissing, ok := validateRelForTest(t, missingRel, []contractsorm.RelationKind{contractsorm.KindMorphTo}, "MorphTo", reflect.TypeFor[morphToAuthor]())
		assert.False(t, ok)
		assert.ErrorIs(t, relBuilderErrForTest(t, validatedMissing), errors.OrmRelationNotFound)
	})

	t.Run("MorphTo currently pointing to a different model type rejects reads/Touch/RawUpdate with OrmRelationModelMismatch but allows Associate & Dissociate", func(t *testing.T) {
		builder, recorder := newRelationTestBuilder(t)

		// Child currently points to morph_to_author (ID=9), including zero-ID case for Touch guard check.
		child := &morphToChild{ID: 11, ImageableType: "morph_to_author", ImageableID: 0}
		rawRel := builder.Related(child, "Imageable")

		typedRel, ok := validateRelForTest(
			t,
			rawRel,
			[]contractsorm.RelationKind{contractsorm.KindMorphTo},
			"MorphTo",
			reflect.TypeFor[morphToSoftTarget](),
		)
		require.True(t, ok, "MorphTo model mismatch must still return (rewrapped, true) so Associate/Dissociate remain usable")

		morphRel, isMorphTo := typedRel.(contractsorm.MorphToRelation)
		require.True(t, isMorphTo, "rewrapped MorphTo must retain MorphToRelation concrete leaf")

		// All read / touch / raw-update terminals must return OrmRelationModelMismatch!
		var dest morphToSoftTarget
		var destList []morphToSoftTarget
		assert.ErrorIs(t, morphRel.GetResults(&dest), errors.OrmRelationModelMismatch)
		assert.ErrorIs(t, morphRel.First(&dest), errors.OrmRelationModelMismatch)
		assert.ErrorIs(t, morphRel.Get(&destList), errors.OrmRelationModelMismatch)
		_, err := morphRel.Count()
		assert.ErrorIs(t, err, errors.OrmRelationModelMismatch)
		_, err = morphRel.Exists()
		assert.ErrorIs(t, err, errors.OrmRelationModelMismatch)
		_, err = morphRel.RawUpdate(map[string]any{"id": 2})
		assert.ErrorIs(t, err, errors.OrmRelationModelMismatch)
		_, err = morphRel.Touch()
		assert.ErrorIs(t, err, errors.OrmRelationModelMismatch)
		assert.Empty(t, recorder.take(), "guarded terminals must not execute SQL")

		// Associate(newOwner) succeeds cleanly on a fresh write session!
		newTarget := &morphToSoftTarget{ID: 42}
		require.NoError(t, morphRel.Associate(newTarget))
		assert.Equal(t, "morph_to_soft_target", child.ImageableType)
		assert.Equal(t, uint(42), child.ImageableID)
		stmts := recorder.take()
		require.Len(t, stmts, 1)
		assert.Contains(t, stmts[0].query, `update "morph_to_children"`)

		// Dissociate() also succeeds cleanly on the same mismatched handle!
		require.NoError(t, morphRel.Dissociate())
		assert.Equal(t, "", child.ImageableType)
		assert.Equal(t, uint(0), child.ImageableID)
		stmts = recorder.take()
		require.Len(t, stmts, 1)
		assert.Contains(t, stmts[0].query, `update "morph_to_children"`)
	})

	t.Run("MorphTo pointing to unregistered morph type rejects reads/Touch/RawUpdate with OrmMorphTypeUnknown but allows Associate & Dissociate", func(t *testing.T) {
		builder, recorder := newRelationTestBuilder(t)

		child := &morphToChild{ID: 15, ImageableType: "stale_deleted_class", ImageableID: 77}
		rawRel := builder.Related(child, "Imageable")

		typedRel, ok := validateRelForTest(
			t,
			rawRel,
			[]contractsorm.RelationKind{contractsorm.KindMorphTo},
			"MorphTo",
			reflect.TypeFor[morphToAuthor](),
		)
		require.True(t, ok)

		morphRel, isMorphTo := typedRel.(contractsorm.MorphToRelation)
		require.True(t, isMorphTo)

		var dest morphToAuthor
		var destList []morphToAuthor
		assert.ErrorIs(t, morphRel.GetResults(&dest), errors.OrmMorphTypeUnknown)
		assert.ErrorIs(t, morphRel.First(&dest), errors.OrmMorphTypeUnknown)
		assert.ErrorIs(t, morphRel.Get(&destList), errors.OrmMorphTypeUnknown)
		_, err := morphRel.Count()
		assert.ErrorIs(t, err, errors.OrmMorphTypeUnknown)
		_, err = morphRel.Exists()
		assert.ErrorIs(t, err, errors.OrmMorphTypeUnknown)
		_, err = morphRel.RawUpdate(map[string]any{"id": 1})
		assert.ErrorIs(t, err, errors.OrmMorphTypeUnknown)
		_, err = morphRel.Touch()
		assert.ErrorIs(t, err, errors.OrmMorphTypeUnknown)
		assert.Empty(t, recorder.take())

		// Re-associate to a valid owner repairs the stale morph type!
		require.NoError(t, morphRel.Associate(&morphToAuthor{ID: 88}))
		assert.Equal(t, "morph_to_author", child.ImageableType)
		assert.Equal(t, uint(88), child.ImageableID)
		require.Len(t, recorder.take(), 1)

		// Disassociate clears both columns cleanly!
		require.NoError(t, morphRel.Disassociate())
		assert.Equal(t, "", child.ImageableType)
		assert.Equal(t, uint(0), child.ImageableID)
		require.Len(t, recorder.take(), 1)
	})
}

// ---------------------------------------------------------------------------
// H2: Value-Embedding Overrides on HasOneThrough, MorphTo, and MorphToMany
// ---------------------------------------------------------------------------

func TestDeepReview_H2_ValueEmbeddingLeafOverrides(t *testing.T) {
	t.Run("HasOneThrough WithDefault preserves *hasOneThroughRelationQuery leaf", func(t *testing.T) {
		builder, _ := newRelationTestBuilder(t)

		rel, ok := builder.Related(&drRelThroughCountry{ID: 0}, "FeaturedPost").(contractsorm.HasOneThroughRelation)
		require.True(t, ok)

		chained := rel.WithDefault(map[string]any{"title": "fallback_post"})
		// Only *hasOneThroughRelationQuery implements QualifySubSelectColumn.
		subSelector, hasLeafMethod := chained.(interface{ QualifySubSelectColumn(string) string })
		require.True(t, hasLeafMethod, "WithDefault on HasOneThrough must preserve concrete *hasOneThroughRelationQuery")
		assert.Equal(t, "featured_post.id", subSelector.QualifySubSelectColumn("id"))

		var post drRelThroughPost
		require.NoError(t, chained.GetResults(&post))
		assert.Equal(t, "fallback_post", post.Title)
	})

	t.Run("MorphTo WithDefault preserves *morphToRelationQuery leaf", func(t *testing.T) {
		registerMorphTargets(t)
		builder, _ := newRelationTestBuilder(t)

		rel, ok := builder.Related(&morphToChild{ID: 1, ImageableType: "morph_to_author", ImageableID: 0}, "Imageable").(contractsorm.MorphToRelation)
		require.True(t, ok)

		chained := rel.WithDefault(true)
		morphLeaf, stillMorph := chained.(contractsorm.MorphToRelation)
		require.True(t, stillMorph, "WithDefault on MorphTo must preserve concrete *morphToRelationQuery")
		assert.Equal(t, "imageable_type", morphLeaf.MorphType())
	})

	t.Run("MorphToMany fluent BelongsToManyRelation methods all preserve *morphToManyRelationQuery leaf", func(t *testing.T) {
		morphmap.Reset()
		t.Cleanup(morphmap.Reset)

		builder, _ := newRelationTestBuilder(t)
		start := func() contractsorm.MorphToManyRelation {
			rel, ok := builder.Related(&morphToManyParent{ID: 3}, "Tags").(contractsorm.MorphToManyRelation)
			require.True(t, ok)
			return rel
		}

		steps := []struct {
			name string
			call func(contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation
		}{
			{"WherePivot", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WherePivot("role", "admin")
			}},
			{"OrWherePivot", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrWherePivot("role", "editor")
			}},
			{"WherePivotIn", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WherePivotIn("role", []any{"a", "b"})
			}},
			{"WherePivotNotIn", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WherePivotNotIn("role", []any{"c"})
			}},
			{"OrWherePivotIn", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrWherePivotIn("role", []any{"d"})
			}},
			{"OrWherePivotNotIn", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrWherePivotNotIn("role", []any{"e"})
			}},
			{"WherePivotNull", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WherePivotNull("deleted_at")
			}},
			{"WherePivotNotNull", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WherePivotNotNull("deleted_at")
			}},
			{"OrWherePivotNull", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrWherePivotNull("deleted_at")
			}},
			{"OrWherePivotNotNull", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrWherePivotNotNull("deleted_at")
			}},
			{"WherePivotBetween", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WherePivotBetween("score", 1, 10)
			}},
			{"WherePivotNotBetween", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WherePivotNotBetween("score", 1, 10)
			}},
			{"OrWherePivotBetween", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrWherePivotBetween("score", 1, 10)
			}},
			{"OrWherePivotNotBetween", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrWherePivotNotBetween("score", 1, 10)
			}},
			{"WithPivotValue", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WithPivotValue("tier", "gold")
			}},
			{"OrderByPivot", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrderByPivot("score", "asc")
			}},
			{"OrderByPivotDesc", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.OrderByPivotDesc("score")
			}},
			{"WithPivot", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.WithPivot("tier", "score")
			}},
			{"As", func(r contractsorm.MorphToManyRelation) contractsorm.BelongsToManyRelation {
				return r.As("Subscription")
			}},
		}

		for _, step := range steps {
			t.Run(step.name, func(t *testing.T) {
				out := step.call(start())
				morphRel, ok := out.(contractsorm.MorphToManyRelation)
				require.True(t, ok, "%s must preserve *morphToManyRelationQuery", step.name)
				assert.Equal(t, "taggable_type", morphRel.MorphType())

				// NewPivot must still dispatch to MorphToMany's MorphPivot override!
				piv, err := out.NewPivot(map[string]any{"role": "lead"}, false)
				require.NoError(t, err)
				_, isMorphPivot := piv.(*relations.MorphPivot)
				assert.True(t, isMorphPivot, "%s must keep MorphToMany NewPivot override", step.name)
			})
		}
	})
}
