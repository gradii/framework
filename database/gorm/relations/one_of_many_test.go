package relations_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
)

type subSelectColumnQualifier interface {
	QualifySubSelectColumn(column string) string
}

type oomUser struct {
	ID uint `gorm:"column:id;primaryKey"`

	LatestLogin        *oomLogin          `gorm:"-"`
	Logins             *oomLogin          `gorm:"-"`
	ManyLogins         []*oomLogin        `gorm:"-"`
	LatestImage        *oomImage          `gorm:"-"`
	Images             *oomImage          `gorm:"-"`
	ManyImages         []*oomImage        `gorm:"-"`
	LatestThroughLogin *oomThroughLogin   `gorm:"-"`
	Intermediates      *oomThroughLogin   `gorm:"-"`
	ManyThroughLogins  []*oomThroughLogin `gorm:"-"`
}

func (oomUser) TableName() string { return "users" }

func (oomUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"LatestLogin": contractsorm.HasOne{
			Related:    &oomLogin{},
			ForeignKey: "user_id",
			OnQuery:    func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.LatestOfMany() },
		},
		"Logins": contractsorm.HasOne{
			Related:    &oomLogin{},
			ForeignKey: "user_id",
			OnQuery:    func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.LatestOfMany() },
		},
		"ManyLogins": contractsorm.HasMany{
			Related:    &oomLogin{},
			ForeignKey: "user_id",
		},
		"LatestImage": contractsorm.MorphOne{
			Related: &oomImage{},
			Name:    "imageable",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.LatestOfMany() },
		},
		"Images": contractsorm.MorphOne{
			Related: &oomImage{},
			Name:    "imageable",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.LatestOfMany() },
		},
		"ManyImages": contractsorm.MorphMany{
			Related: &oomImage{},
			Name:    "imageable",
		},
		"LatestThroughLogin": contractsorm.HasOneThrough{
			Related: &oomThroughLogin{},
			Through: &oomIntermediate{},
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.LatestOfMany() },
		},
		"Intermediates": contractsorm.HasOneThrough{
			Related: &oomThroughLogin{},
			Through: &oomIntermediate{},
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.LatestOfMany() },
		},
		"ManyThroughLogins": contractsorm.HasManyThrough{
			Related: &oomThroughLogin{},
			Through: &oomIntermediate{},
		},
	}
}

type oomLogin struct {
	ID     uint `gorm:"column:id;primaryKey"`
	UserID uint `gorm:"column:user_id"`
}

func (oomLogin) TableName() string { return "logins" }

type oomImage struct {
	ID            uint   `gorm:"column:id;primaryKey"`
	ImageableID   uint   `gorm:"column:imageable_id"`
	ImageableType string `gorm:"column:imageable_type"`
}

func (oomImage) TableName() string { return "images" }

type oomIntermediate struct {
	ID     uint `gorm:"column:id;primaryKey"`
	UserID uint `gorm:"column:user_id"`
}

func (oomIntermediate) TableName() string { return "intermediates" }

type oomThroughLogin struct {
	ID             uint `gorm:"column:id;primaryKey"`
	IntermediateID uint `gorm:"column:intermediate_id"`
}

func (oomThroughLogin) TableName() string { return "logins" }

func TestOneOfMany_QualifySubSelectColumn(t *testing.T) {
	builder, _ := newRelationTestBuilder(t)
	user := &oomUser{ID: 1}

	t.Run("HasOne plain and table-prefixed column", func(t *testing.T) {
		rel, ok := builder.Related(user, "LatestLogin").(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "latest_login.id", rel.QualifySubSelectColumn("id"))
		assert.Equal(t, "latest_login.id", rel.QualifySubSelectColumn("logins.id"))
		assert.Equal(t, "latest_login.id", rel.QualifySubSelectColumn("public.logins.id"))
	})

	t.Run("HasOne related table collision appends _of_many", func(t *testing.T) {
		rel, ok := builder.Related(user, "Logins").(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "logins_of_many.id", rel.QualifySubSelectColumn("id"))
		assert.Equal(t, "logins_of_many.id", rel.QualifySubSelectColumn("logins.id"))
	})

	t.Run("MorphOne plain and related table collision", func(t *testing.T) {
		rel, ok := builder.Related(user, "LatestImage").(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "latest_image.id", rel.QualifySubSelectColumn("id"))
		assert.Equal(t, "latest_image.id", rel.QualifySubSelectColumn("images.id"))

		colliding, ok := builder.Related(user, "Images").(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "images_of_many.id", colliding.QualifySubSelectColumn("images.id"))
	})

	t.Run("HasOneThrough plain and through table collision", func(t *testing.T) {
		rel, ok := builder.Related(user, "LatestThroughLogin").(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "latest_through_login.id", rel.QualifySubSelectColumn("id"))
		assert.Equal(t, "latest_through_login.id", rel.QualifySubSelectColumn("logins.id"))

		colliding, ok := builder.Related(user, "Intermediates").(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "intermediates_of_many.id", colliding.QualifySubSelectColumn("id"))
	})

	t.Run("chained table collision appends _of_many repeatedly", func(t *testing.T) {
		wrapped := relations.Wrap(nil, user, "Items", relations.RelationInfo{
			Kind:         relations.KindHasOneThrough,
			RelatedTable: "items",
			ThroughTable: "items_of_many",
		}, relations.Hooks{})
		rel, ok := wrapped.(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "items_of_many_of_many.id", rel.QualifySubSelectColumn("items.id"))
	})

	t.Run("many-result kinds do not expose QualifySubSelectColumn until narrowed with One()", func(t *testing.T) {
		manyHas := builder.Related(user, "ManyLogins")
		_, ok := manyHas.(subSelectColumnQualifier)
		assert.False(t, ok)
		narrowedHas, ok := manyHas.(contractsorm.HasManyRelation).One().(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "many_logins.id", narrowedHas.QualifySubSelectColumn("logins.id"))

		manyMorph := builder.Related(user, "ManyImages")
		_, ok = manyMorph.(subSelectColumnQualifier)
		assert.False(t, ok)
		narrowedMorph, ok := manyMorph.(contractsorm.MorphManyRelation).One().(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "many_images.id", narrowedMorph.QualifySubSelectColumn("images.id"))

		manyThrough := builder.Related(user, "ManyThroughLogins")
		_, ok = manyThrough.(subSelectColumnQualifier)
		assert.False(t, ok)
		narrowedThrough, ok := manyThrough.(contractsorm.HasManyThroughRelation).One().(subSelectColumnQualifier)
		require.True(t, ok)
		assert.Equal(t, "many_through_logins.id", narrowedThrough.QualifySubSelectColumn("logins.id"))
	})
}
