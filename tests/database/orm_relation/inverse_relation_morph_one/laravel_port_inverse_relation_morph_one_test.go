package inverse_relation_morph_one

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/support/carbon"
)

func init() {
	morphmap.Register(map[string]any{"test_posts": &inverseMorphOnePost{}})
}

// --- models ------------------------------------------------------------------

type inverseMorphOnePost struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Image        *inverseMorphOneImage `gorm:"-"`
	GuessedImage *inverseMorphOneImage `gorm:"-"`
}

func (inverseMorphOnePost) TableName() string { return "test_posts" }

func (inverseMorphOnePost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Image":        contractsorm.MorphOne{Related: &inverseMorphOneImage{}, Name: "imageable", Inverse: "Imageable"},
		"GuessedImage": contractsorm.MorphOne{Related: &inverseMorphOneImage{}, Name: "imageable", Inverse: "Imageable"},
	}
}

type inverseMorphOneImage struct {
	ID            uint             `gorm:"column:id;primaryKey;autoIncrement"`
	ImageableType string           `gorm:"column:imageable_type"`
	ImageableID   uint             `gorm:"column:imageable_id"`
	CreatedAt     *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt     *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Imageable any `gorm:"-"`
}

func (inverseMorphOneImage) TableName() string { return "test_images" }

func (inverseMorphOneImage) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Imageable": contractsorm.MorphTo{Name: "imageable"},
	}
}

// --- schema and helpers ------------------------------------------------------

func inverseMorphOneSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table test_posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table test_images (id integer primary key autoincrement, imageable_type varchar not null, imageable_id integer not null, created_at datetime null, updated_at datetime null)`,
	)
}

func inverseMorphOneCreatePost(t *testing.T, tx *contractsorm.Tx) inverseMorphOnePost {
	t.Helper()

	post := inverseMorphOnePost{}
	require.NoError(t, tx.Query[inverseMorphOnePost]().Create(&post))
	require.NotZero(t, post.ID, "Create must read the generated key back")

	return post
}

func inverseMorphOneSeedImages(t *testing.T, tx *contractsorm.Tx, count int) {
	t.Helper()

	for i := 0; i < count; i++ {
		post := inverseMorphOneCreatePost(t, tx)

		image := inverseMorphOneImage{}
		require.NoError(t, tx.MorphOne[inverseMorphOneImage](&post, "Image").Create(&image))
	}
}

func inverseMorphOneLoadImageable(t *testing.T, tx *contractsorm.Tx, image *inverseMorphOneImage) *inverseMorphOnePost {
	t.Helper()

	require.NoError(t, tx.Query[inverseMorphOneImage]().Load(image, "Imageable"))
	parent, ok := image.Imageable.(*inverseMorphOnePost)
	require.True(t, ok, "the MorphTo load must resolve test_posts through the morph map")

	return parent
}

func inverseMorphOneAssertChaperoned(t *testing.T, image *inverseMorphOneImage, post *inverseMorphOnePost) {
	t.Helper()

	require.NotNil(t, image.Imageable, "the inverse declaration must link the child back to the parent")
	assert.Same(t, post, image.Imageable)
}

// --- ports of the corpus -----------------------------------------------------

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)
	inverseMorphOneSeedImages(t, tx, 6)

	posts, err := tx.Query[inverseMorphOnePost]().Get()
	require.NoError(t, err)
	require.Len(t, posts, 6)

	for i := range posts {
		post := &posts[i]

		assert.Nil(t, post.Image)

		require.NoError(t, tx.Query[inverseMorphOnePost]().Load(post, "Image"))
		require.NotNil(t, post.Image)

		inverseMorphOneAssertChaperoned(t, post.Image, post)
	}
}

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)
	inverseMorphOneSeedImages(t, tx, 6)

	posts, err := tx.Query[inverseMorphOnePost]().With("Image").Get()
	require.NoError(t, err)
	require.Len(t, posts, 6)

	for i := range posts {
		post := &posts[i]
		require.NotNil(t, post.Image)

		inverseMorphOneAssertChaperoned(t, post.Image, post)
	}
}

func TestInverseRelationMorphOne_MorphOneGuessedInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)
	inverseMorphOneSeedImages(t, tx, 6)

	posts, err := tx.Query[inverseMorphOnePost]().Get()
	require.NoError(t, err)
	require.Len(t, posts, 6)

	for i := range posts {
		post := &posts[i]

		assert.Nil(t, post.GuessedImage)

		require.NoError(t, tx.Query[inverseMorphOnePost]().Load(post, "GuessedImage"))
		require.NotNil(t, post.GuessedImage)

		inverseMorphOneAssertChaperoned(t, post.GuessedImage, post)
	}
}

func TestInverseRelationMorphOne_MorphOneGuessedInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)
	inverseMorphOneSeedImages(t, tx, 6)

	posts, err := tx.Query[inverseMorphOnePost]().With("GuessedImage").Get()
	require.NoError(t, err)
	require.Len(t, posts, 6)

	for i := range posts {
		post := &posts[i]
		require.NotNil(t, post.GuessedImage)

		inverseMorphOneAssertChaperoned(t, post.GuessedImage, post)
	}
}

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenMaking(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)

	post := inverseMorphOneCreatePost(t, tx)

	image, err := tx.MorphOne[inverseMorphOneImage](&post, "Image").FindOrNew(0)
	require.NoError(t, err)
	require.NotNil(t, image)
	assert.Zero(t, image.ID, "make() builds the child without persisting it")

	assert.Equal(t, post.ID, image.ImageableID)
	assert.Equal(t, "test_posts", image.ImageableType)

	resolved, err := tx.MorphTo[inverseMorphOnePost](image, "Imageable").First()
	require.NoError(t, err)
	require.NotNil(t, resolved)
	assert.Equal(t, post.ID, resolved.ID)
}

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenCreating(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)

	post := inverseMorphOneCreatePost(t, tx)

	image := inverseMorphOneImage{}
	require.NoError(t, tx.MorphOne[inverseMorphOneImage](&post, "Image").Create(&image))
	require.NotZero(t, image.ID)

	assert.Equal(t, post.ID, image.ImageableID)
	assert.Equal(t, "test_posts", image.ImageableType)

	parent := inverseMorphOneLoadImageable(t, tx, &image)
	assert.Equal(t, post.ID, parent.ID)
}

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenCreatingQuietly(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)

	post := inverseMorphOneCreatePost(t, tx)

	image := inverseMorphOneImage{}
	require.NoError(t, tx.MorphOne[inverseMorphOneImage](&post, "Image").CreateQuietly(&image))
	require.NotZero(t, image.ID)

	assert.Equal(t, post.ID, image.ImageableID)
	assert.Equal(t, "test_posts", image.ImageableType)

	parent := inverseMorphOneLoadImageable(t, tx, &image)
	assert.Equal(t, post.ID, parent.ID)
}

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenForceCreating(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)

	post := inverseMorphOneCreatePost(t, tx)

	image := inverseMorphOneImage{}
	require.NoError(t, tx.MorphOne[inverseMorphOneImage](&post, "Image").ForceCreate(&image))
	require.NotZero(t, image.ID)

	assert.Equal(t, post.ID, image.ImageableID)
	assert.Equal(t, "test_posts", image.ImageableType)

	parent := inverseMorphOneLoadImageable(t, tx, &image)
	assert.Equal(t, post.ID, parent.ID)
}

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenSaving(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)

	post := inverseMorphOneCreatePost(t, tx)
	image := inverseMorphOneImage{}

	assert.Nil(t, image.Imageable)

	require.NoError(t, tx.MorphOne[inverseMorphOneImage](&post, "Image").Save(&image))
	require.NotZero(t, image.ID)
	assert.Equal(t, post.ID, image.ImageableID)

	parent := inverseMorphOneLoadImageable(t, tx, &image)
	assert.Equal(t, post.ID, parent.ID)
}

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenSavingQuietly(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)

	post := inverseMorphOneCreatePost(t, tx)
	image := inverseMorphOneImage{}

	assert.Nil(t, image.Imageable)

	require.NoError(t, tx.MorphOne[inverseMorphOneImage](&post, "Image").SaveQuietly(&image))
	require.NotZero(t, image.ID)
	assert.Equal(t, post.ID, image.ImageableID)

	parent := inverseMorphOneLoadImageable(t, tx, &image)
	assert.Equal(t, post.ID, parent.ID)
}

func TestInverseRelationMorphOne_MorphOneInverseRelationIsProperlySetToParentWhenUpdating(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphOneSchema(t, tx)

	post := inverseMorphOneCreatePost(t, tx)
	other := inverseMorphOneCreatePost(t, tx)

	image := inverseMorphOneImage{}
	require.NoError(t, tx.MorphOne[inverseMorphOneImage](&other, "Image").Create(&image))

	boundTo := inverseMorphOneLoadImageable(t, tx, &image)
	assert.NotEqual(t, post.ID, boundTo.ID)

	require.NoError(t, tx.MorphOne[inverseMorphOneImage](&post, "Image").Save(&image))
	assert.Equal(t, post.ID, image.ImageableID)

	parent := inverseMorphOneLoadImageable(t, tx, &image)
	assert.Equal(t, post.ID, parent.ID)
}
