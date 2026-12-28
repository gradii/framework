package relation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	frameworkdb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/errors"
)

// --- End-to-End Go 1.27 Generic ORM & Relation Models -------------------------------------------

type grelCountry struct {
	ID    uint64      `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name  string      `gorm:"column:name" db:"name"`
	Users []*grelUser `gorm:"-"`
	Posts []*grelBook `gorm:"-"`
}

func (grelCountry) TableName() string { return "grel_countries" }

func (grelCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Users": contractsorm.HasMany{Related: &grelUser{}, ForeignKey: "country_id", LocalKey: "id"},
		"Books": contractsorm.HasManyThrough{
			Related:        &grelBook{},
			Through:        &grelUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
		"LeadBook": contractsorm.HasOneThrough{
			Related:        &grelBook{},
			Through:        &grelUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
	}
}

type grelUser struct {
	databaseorm.Model
	databaseorm.SoftDeletes
	CountryID  uint64         `gorm:"column:country_id" db:"country_id"`
	Name       string         `gorm:"column:name" db:"name"`
	Email      string         `gorm:"column:email" db:"email"`
	Score      int            `gorm:"column:score" db:"score"`
	Profile    *grelProfile   `gorm:"-"`
	Books      []*grelBook    `gorm:"-"`
	Roles      []*grelRole    `gorm:"-"`
	Avatar     *grelImage     `gorm:"-"`
	Comments   []*grelComment `gorm:"-"`
	BooksCount int64          `gorm:"column:books_count;->" db:"books_count"`
	PubCount   int64          `gorm:"column:pub_count;->" db:"pub_count"`
}

func (grelUser) TableName() string { return "grel_users" }

func (grelUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Profile": contractsorm.HasOne{
			Related:    &grelProfile{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"Books": contractsorm.HasMany{
			Related:    &grelBook{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			Inverse:    "Author",
		},
		"Roles": contractsorm.Many2Many{
			Related:         &grelRole{},
			Table:           "grel_role_user",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "role_id",
			PivotField:      "Pivot",
		},
		"Avatar": contractsorm.MorphOne{
			Related: &grelImage{},
			Name:    "imageable",
		},
		"Comments": contractsorm.MorphMany{
			Related: &grelComment{},
			Name:    "commentable",
		},
	}
}

type grelProfile struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint   `gorm:"column:user_id" db:"user_id"`
	Bio    string `gorm:"column:bio" db:"bio"`
}

func (grelProfile) TableName() string { return "grel_profiles" }

type grelBook struct {
	ID        uint64         `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID    uint           `gorm:"column:user_id" db:"user_id"`
	Title     string         `gorm:"column:title" db:"title"`
	Status    string         `gorm:"column:status" db:"status"`
	Published bool           `gorm:"column:published" db:"published"`
	Author    *grelUser      `gorm:"-"`
	Tags      []*grelTag     `gorm:"-"`
	Comments  []*grelComment `gorm:"-"`
}

func (grelBook) TableName() string { return "grel_books" }

func (grelBook) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Author": contractsorm.BelongsTo{
			Related:    &grelUser{},
			ForeignKey: "user_id",
			OwnerKey:   "id",
		},
		"Tags": contractsorm.MorphToMany{
			Related:         &grelTag{},
			Name:            "taggable",
			Table:           "grel_taggables",
			RelatedPivotKey: "tag_id",
		},
		"Comments": contractsorm.MorphMany{
			Related: &grelComment{},
			Name:    "commentable",
		},
	}
}

type grelRolePivot struct {
	Active int `gorm:"column:active" db:"active"`
	Level  int `gorm:"column:level" db:"level"`
}

func (grelRolePivot) TableName() string { return "grel_role_user" }

type grelRole struct {
	ID    uint64        `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name  string        `gorm:"column:name" db:"name"`
	Guard string        `gorm:"column:guard" db:"guard"`
	Pivot grelRolePivot `gorm:"-"`
}

func (grelRole) TableName() string { return "grel_roles" }

// grelRoleLight omits Pivot struct declaration on purpose so runtime WithPivot("level") hydration
// and call-time pivot columns can also be verified alongside grelRole.
type grelImage struct {
	ID            uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ImageableID   uint   `gorm:"column:imageable_id" db:"imageable_id"`
	ImageableType string `gorm:"column:imageable_type" db:"imageable_type"`
	URL           string `gorm:"column:url" db:"url"`
}

func (grelImage) TableName() string { return "grel_images" }

type grelComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableID   uint   `gorm:"column:commentable_id" db:"commentable_id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	Body            string `gorm:"column:body" db:"body"`
}

func (grelComment) TableName() string { return "grel_comments" }

func (grelComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name: "commentable",
		},
	}
}

type grelTag struct {
	ID    uint64      `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name  string      `gorm:"column:name" db:"name"`
	Books []*grelBook `gorm:"-"`
}

func (grelTag) TableName() string { return "grel_tags" }

func (grelTag) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Books": contractsorm.MorphedByMany{
			Related:         &grelBook{},
			Name:            "taggable",
			Table:           "grel_taggables",
			ForeignPivotKey: "tag_id",
			RelatedPivotKey: "taggable_id",
		},
	}
}

func setupGenericRelationSchema(t *testing.T) *contractsorm.Tx {
	t.Helper()

	databaseorm.MorphMap(map[string]any{
		"grel_users": &grelUser{},
		"grel_books": &grelBook{},
	}, false)
	t.Cleanup(morphmap.Reset)

	h := newRelationQuery(t)
	runRelationSchema(t, h,
		`create table grel_countries (id integer primary key autoincrement, name text)`,
		`create table grel_users (id integer primary key autoincrement, country_id integer default 0, name text, email text unique, score integer default 0, created_at datetime, updated_at datetime, deleted_at datetime)`,
		`create table grel_profiles (id integer primary key autoincrement, user_id integer, bio text)`,
		`create table grel_books (id integer primary key autoincrement, user_id integer, title text, status text default '', published integer default 0)`,
		`create table grel_roles (id integer primary key autoincrement, name text, guard text default 'web')`,
		`create table grel_role_user (user_id integer, role_id integer, active integer default 1, level integer default 1)`,
		`create table grel_images (id integer primary key autoincrement, imageable_id integer, imageable_type text, url text)`,
		`create table grel_comments (id integer primary key autoincrement, commentable_id integer, commentable_type text, body text)`,
		`create table grel_tags (id integer primary key autoincrement, name text)`,
		`create table grel_taggables (tag_id integer, taggable_id integer, taggable_type text)`,
	)

	return h
}

func TestModelQueryGeneric_CRUDReadsNotFoundAndPagination(t *testing.T) {
	h := setupGenericRelationSchema(t)

	// 1. Misses on empty table return (nil, nil) for First / Find / Fresh, and error for *OrFail
	miss, err := h.Query[grelUser]().Where("email", "nobody@example.com").First()
	require.NoError(t, err)
	assert.Nil(t, miss, "First() must return (nil, nil) when no row matches")

	missFind, err := h.Query[grelUser]().Find(999)
	require.NoError(t, err)
	assert.Nil(t, missFind, "Find() must return (nil, nil) when no row matches")

	unpersisted := &grelUser{Name: "Ghost"}
	missFresh, err := h.Query[grelUser]().Fresh(unpersisted)
	require.NoError(t, err)
	assert.Nil(t, missFresh, "Fresh() on keyless model must return (nil, nil)")

	_, err = h.Query[grelUser]().Where("email", "nobody@example.com").FirstOrFail()
	require.ErrorIs(t, err, errors.OrmRecordNotFound)

	_, err = h.Query[grelUser]().FindOrFail(999)
	require.ErrorIs(t, err, errors.OrmRecordNotFound)

	emptyVal, foundVal, err := h.Query[grelUser]().Where("email", "nobody@example.com").ValueOf[int]("score")
	require.NoError(t, err)
	assert.False(t, foundVal)
	assert.Zero(t, emptyVal)

	_, err = h.Query[grelUser]().Where("email", "nobody@example.com").ValueOrFailOf[int]("score")
	require.ErrorIs(t, err, errors.OrmRecordNotFound)

	// 2. Create, CreateMany, CreatePtrs, FirstOrCreate, UpdateOrCreate, PluckValues, PluckMap, ValueOf
	alice := &grelUser{Name: "Alice", Email: "alice@example.com", Score: 0}
	require.NoError(t, h.Query[grelUser]().WithZero("score").Create(alice))
	require.NotZero(t, alice.ID)

	batch := []grelUser{
		{Name: "Bob", Email: "bob@example.com", Score: 20},
		{Name: "Carol", Email: "carol@example.com", Score: 40},
	}
	require.NoError(t, h.Query[grelUser]().CreateMany(batch))
	assert.NotZero(t, batch[0].ID)
	assert.NotZero(t, batch[1].ID)

	// Hit with Score == 0 still returns non-nil *grelUser and ValueOf reports found == true!
	foundAlice, err := h.Query[grelUser]().WhereKey(alice.ID).First()
	require.NoError(t, err)
	require.NotNil(t, foundAlice)
	assert.Equal(t, "Alice", foundAlice.Name)

	aliceScore, scoreFound, err := h.Query[grelUser]().WhereKey(alice.ID).ValueOf[int]("score")
	require.NoError(t, err)
	assert.True(t, scoreFound, "ValueOf[int] must report found=true even when column value is 0")
	assert.Equal(t, 0, aliceScore)

	foc, err := h.Query[grelUser]().FirstOrCreate(
		map[string]any{"email": "dave@example.com"},
		map[string]any{"name": "Dave", "score": 60},
	)
	require.NoError(t, err)
	require.NotNil(t, foc)
	assert.Equal(t, "Dave", foc.Name)

	uoc, err := h.Query[grelUser]().UpdateOrCreate(
		map[string]any{"email": "dave@example.com"},
		map[string]any{"score": 80},
	)
	require.NoError(t, err)
	assert.Equal(t, 80, uoc.Score)

	daveScore, daveFound, err := h.Query[grelUser]().WhereKey(uoc.ID).ValueOf[int]("score")
	require.NoError(t, err)
	assert.True(t, daveFound)
	assert.Equal(t, 80, daveScore)

	names, err := h.Query[grelUser]().OrderBy("id").PluckValues[string]("name")
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "Bob", "Carol", "Dave"}, names)

	nameByID, err := h.Query[grelUser]().OrderBy("id").PluckMap[uint, string]("name", "id")
	require.NoError(t, err)
	assert.Equal(t, map[uint]string{
		alice.ID:    "Alice",
		batch[0].ID: "Bob",
		batch[1].ID: "Carol",
		uoc.ID:      "Dave",
	}, nameByID)

	manyFound, err := h.Query[grelUser]().OrderBy("id").FindMany([]any{alice.ID, uoc.ID})
	require.NoError(t, err)
	require.Len(t, manyFound, 2)
	assert.Equal(t, "Alice", manyFound[0].Name)
	assert.Equal(t, "Dave", manyFound[1].Name)

	// 3. Paginate, SimplePaginate, ChunkById, Clone
	baseActive := h.Query[grelUser]().Where("score", ">=", 0)
	totalCount, err := baseActive.Clone().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(4), totalCount)

	page1, total, err := baseActive.Clone().OrderBy("id").Paginate(1, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)
	require.Len(t, page1, 2)

	spItems, hasMore, err := baseActive.Clone().OrderBy("id").SimplePaginate(1, 2)
	require.NoError(t, err)
	assert.True(t, hasMore)
	require.Len(t, spItems, 2)

	var chunkedNames []string
	err = h.Query[grelUser]().ChunkById(2, func(items []grelUser, _ int) error {
		for _, item := range items {
			chunkedNames = append(chunkedNames, item.Name)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "Bob", "Carol", "Dave"}, chunkedNames)

	// 4. SoftDeletes & Fresh / Refresh
	_, err = h.Query[grelUser]().WhereKey(alice.ID).Delete()
	require.NoError(t, err)

	afterSoftDelete, err := h.Query[grelUser]().Find(alice.ID)
	require.NoError(t, err)
	assert.Nil(t, afterSoftDelete)

	trashedAlice, err := h.Query[grelUser]().OnlyTrashed().First()
	require.NoError(t, err)
	require.NotNil(t, trashedAlice)
	assert.Equal(t, alice.ID, trashedAlice.ID)

	_, err = h.Query[grelUser]().WhereKey(alice.ID).Restore()
	require.NoError(t, err)

	freshAlice, err := h.Query[grelUser]().Fresh(alice)
	require.NoError(t, err)
	require.NotNil(t, freshAlice)
	assert.False(t, freshAlice.DeletedAt.Valid)

	_, err = h.Query[grelUser]().WhereKey(alice.ID).ForceDelete()
	require.NoError(t, err)

	deletedFresh, err := h.Query[grelUser]().Fresh(alice)
	require.NoError(t, err)
	assert.Nil(t, deletedFresh, "Fresh() after hard delete must return (nil, nil)")
}

type grelEventCapture struct {
	databaseorm.Model
	Name  string `gorm:"column:name"`
	Score int    `gorm:"column:score"`

	onSaving func(contractsorm.Event) error
}

func (grelEventCapture) TableName() string { return "grel_users" }

func (m *grelEventCapture) DispatchesEvents() map[contractsorm.EventType]func(contractsorm.Event) error {
	return map[contractsorm.EventType]func(contractsorm.Event) error{
		contractsorm.EventSaving: func(e contractsorm.Event) error {
			if m.onSaving != nil {
				return m.onSaving(e)
			}
			return nil
		},
	}
}

func TestModelQueryGeneric_PreservesEventGetOriginalAndIsDirty(t *testing.T) {
	h := setupGenericRelationSchema(t)

	// Without explicit .Model(&orig), targetModel must NOT pollute GetOriginal / IsDirty!
	var (
		createOrigName  any = "sentinel"
		createOrigScore any = "sentinel"
		createNameDirty bool
	)
	created := &grelEventCapture{
		Name:  "Observed",
		Score: 10,
		onSaving: func(e contractsorm.Event) error {
			createOrigName = e.GetOriginal("name")
			createOrigScore = e.GetOriginal("score")
			createNameDirty = e.IsDirty("name")
			return nil
		},
	}
	require.NoError(t, h.Query[grelEventCapture]().Create(created))
	assert.Nil(t, createOrigName, "GetOriginal(name) on Create must remain nil, not empty string from targetModel")
	assert.Nil(t, createOrigScore, "GetOriginal(score) on Create must remain nil, not 0 from targetModel")
	assert.True(t, createNameDirty, "IsDirty(name) on Create must be true")

	// With explicit .Model(&orig), GetOriginal reads orig's previous value!
	var (
		updateOriginal any
		updateAttr     any
	)
	origSnapshot := *created
	origSnapshot.onSaving = func(e contractsorm.Event) error {
		updateOriginal = e.GetOriginal("name")
		updateAttr = e.GetAttribute("name")
		return nil
	}
	updated := *created
	updated.Name = "Renamed"
	updated.onSaving = origSnapshot.onSaving
	require.NoError(t, h.Query[grelEventCapture]().Model(&origSnapshot).Save(&updated))
	assert.Equal(t, "Observed", updateOriginal)
	assert.Equal(t, "Renamed", updateAttr)
}

func TestModelQueryGeneric_TransactionsAndTypedRelationsEndToEnd(t *testing.T) {
	h := setupGenericRelationSchema(t)

	// 1. h.Transaction(func(tx *contractsorm.Tx) error) — rollback on error, commit on success,
	//    plus BeginTransaction + Rollback on Query[T]
	txQ, err := h.Query[grelCountry]().BeginTransaction()
	require.NoError(t, err)
	assert.True(t, txQ.InTransaction())
	require.NoError(t, txQ.Create(&grelCountry{Name: "RolledBackLand"}))
	require.NoError(t, txQ.Rollback())

	err = h.Transaction(func(tx *contractsorm.Tx) error {
		assert.True(t, tx.InTransaction())
		require.NoError(t, tx.Query[grelCountry]().Create(&grelCountry{Name: "AbortedTxLand"}))
		return errors.OrmRecordNotFound
	})
	require.ErrorIs(t, err, errors.OrmRecordNotFound)

	cnt, err := h.Query[grelCountry]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), cnt)

	var (
		country *grelCountry
		user    *grelUser
	)
	err = h.Transaction(func(tx *contractsorm.Tx) error {
		country = &grelCountry{Name: "GoLand"}
		if err := tx.Query[grelCountry]().Create(country); err != nil {
			return err
		}
		user = &grelUser{CountryID: country.ID, Name: "Alice", Email: "alice@go.dev"}
		return tx.Query[grelUser]().Create(user)
	})
	require.NoError(t, err)
	require.NotZero(t, country.ID)
	require.NotZero(t, user.ID)

	// 2. h.HasMany[R]: chained WithAttributes + Create preserves FK stamping + pending attrs + Inverse chaperone!
	booksRel := h.HasMany[grelBook](user, "Books")
	book1 := &grelBook{Title: "Concurrency in Go", Published: true}
	require.NoError(t, booksRel.WithAttributes(map[string]any{"status": "published"}).Create(book1))
	assert.Equal(t, user.ID, book1.UserID, "FK must be stamped even after chaining WithAttributes")
	assert.Equal(t, "published", book1.Status, "pending WithAttributes must apply")
	assert.Same(t, user, book1.Author, "Inverse chaperone must link parent pointer")

	draftBook := &grelBook{Title: "Draft Book", Published: false}
	require.NoError(t, h.HasMany[grelBook](user, "Books").
		WithAttributes(map[string]any{"status": "draft"}).
		Create(draftBook))

	pubBooks, err := h.HasMany[grelBook](user, "Books").
		Where("published", true).
		GetResults()
	require.NoError(t, err)
	require.Len(t, pubBooks, 1)
	assert.Equal(t, "Concurrency in Go", pubBooks[0].Title)

	// Also exercise h.Related[R]
	relatedBooks, err := h.Related[grelBook](user, "Books").OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, relatedBooks, 2)

	// Narrow HasMany -> HasOne via One()
	latestBook, err := h.HasMany[grelBook](user, "Books").
		One().
		OrderByDesc("id").
		GetResults()
	require.NoError(t, err)
	require.NotNil(t, latestBook)
	assert.Equal(t, "Draft Book", latestBook.Title)

	// 3. h.HasOne[R]: (nil, nil) on miss vs WithDefault materialisation
	noProfile, err := h.HasOne[grelProfile](user, "Profile").GetResults()
	require.NoError(t, err)
	assert.Nil(t, noProfile, "HasOne GetResults without WithDefault must return (nil, nil) on miss")

	defaultProfile, err := h.HasOne[grelProfile](user, "Profile").
		WithDefault(map[string]any{"bio": "default-bio"}).
		GetResults()
	require.NoError(t, err)
	require.NotNil(t, defaultProfile)
	assert.Equal(t, "default-bio", defaultProfile.Bio)
	assert.Equal(t, user.ID, defaultProfile.UserID)

	// 4. h.BelongsTo[R]: Associate, GetResults, Dissociate
	user2 := &grelUser{CountryID: country.ID, Name: "Bob", Email: "bob@go.dev"}
	require.NoError(t, h.Query[grelUser]().Create(user2))

	authorRel := h.BelongsTo[grelUser](draftBook, "Author")
	require.NoError(t, authorRel.Associate(user2))
	assert.Equal(t, user2.ID, draftBook.UserID)

	gotAuthor, err := h.BelongsTo[grelUser](draftBook, "Author").GetResults()
	require.NoError(t, err)
	require.NotNil(t, gotAuthor)
	assert.Equal(t, "Bob", gotAuthor.Name)

	// 5. h.BelongsToMany[R] & h.Many2Many[R]: Where + WherePivot + OrderByPivotDesc in any order
	rAdmin := &grelRole{Name: "admin", Guard: "web"}
	rEditor := &grelRole{Name: "editor", Guard: "web"}
	rApi := &grelRole{Name: "api-bot", Guard: "api"}
	require.NoError(t, h.Query[grelRole]().CreatePtrs([]*grelRole{rAdmin, rEditor, rApi}))

	rolesRel := h.BelongsToMany[grelRole](user, "Roles")
	require.NoError(t, rolesRel.AttachWithPivot(map[any]map[string]any{
		rAdmin.ID:  {"active": 1, "level": 10},
		rEditor.ID: {"active": 1, "level": 5},
		rApi.ID:    {"active": 1, "level": 99},
	}))

	activeWebRoles, err := h.Many2Many[grelRole](user, "Roles").
		Where("guard", "web").
		WherePivot("active", 1).
		OrderByPivotDesc("level").
		GetResults()
	require.NoError(t, err)
	require.Len(t, activeWebRoles, 2)
	assert.Equal(t, "admin", activeWebRoles[0].Name)
	assert.Equal(t, 10, activeWebRoles[0].Pivot.Level)
	assert.Equal(t, "editor", activeWebRoles[1].Name)

	// 6. h.HasOneThrough[R], h.HasManyThrough[R] & WithTrashedParents
	leadBook, err := h.HasOneThrough[grelBook](country, "LeadBook").OrderBy("id").GetResults()
	require.NoError(t, err)
	require.NotNil(t, leadBook)
	assert.Equal(t, book1.ID, leadBook.ID)

	throughBooks, err := h.HasManyThrough[grelBook](country, "Books").
		OrderBy("id").
		GetResults()
	require.NoError(t, err)
	require.Len(t, throughBooks, 2)

	// Soft-delete Bob; default HasManyThrough hides Bob's book, WithTrashedParents includes it!
	_, err = h.Query[grelUser]().WhereKey(user2.ID).Delete()
	require.NoError(t, err)

	visibleThrough, err := h.HasManyThrough[grelBook](country, "Books").GetResults()
	require.NoError(t, err)
	require.Len(t, visibleThrough, 1)

	withTrashedThrough, err := h.HasManyThrough[grelBook](country, "Books").
		WithTrashedParents().
		GetResults()
	require.NoError(t, err)
	require.Len(t, withTrashedThrough, 2)

	// 7. h.MorphOne[R], h.MorphMany[R], h.MorphTo[R], h.MorphToMany[R], h.MorphedByMany[R]
	avatarRel := h.MorphOne[grelImage](user, "Avatar")
	assert.Equal(t, "imageable_type", avatarRel.MorphType())
	require.NoError(t, avatarRel.Create(&grelImage{URL: "https://example.com/a.png"}))

	gotAvatar, err := h.MorphOne[grelImage](user, "Avatar").GetResults()
	require.NoError(t, err)
	require.NotNil(t, gotAvatar)
	assert.Equal(t, "https://example.com/a.png", gotAvatar.URL)

	comment := &grelComment{Body: "Nice!"}
	require.NoError(t, h.MorphMany[grelComment](user, "Comments").Create(comment))

	commentOwner, err := h.MorphTo[grelUser](comment, "Commentable").GetResults()
	require.NoError(t, err)
	require.NotNil(t, commentOwner)
	assert.Equal(t, user.ID, commentOwner.ID)

	tag := &grelTag{Name: "generics"}
	require.NoError(t, h.Query[grelTag]().Create(tag))
	require.NoError(t, h.MorphToMany[grelTag](book1, "Tags").Attach([]any{tag.ID}))

	gotTags, err := h.MorphToMany[grelTag](book1, "Tags").GetResults()
	require.NoError(t, err)
	require.Len(t, gotTags, 1)
	assert.Equal(t, "generics", gotTags[0].Name)

	taggedBooks, err := h.MorphedByMany[grelBook](tag, "Books").GetResults()
	require.NoError(t, err)
	require.Len(t, taggedBooks, 1)
	assert.Equal(t, book1.ID, taggedBooks[0].ID)

	// 8. Go 1.27 generic relation chainers: WithRel[R], WhereHasRel[R], WithCountRel[R] on Query[T]
	usersWithBooks, err := h.Query[grelUser]().
		WithRel[grelBook]("Books", func(q contractsorm.Query[grelBook]) contractsorm.Query[grelBook] {
		return q.Where("published", true)
	}).
		WhereHasRel[grelBook]("Books", func(q contractsorm.Query[grelBook]) contractsorm.Query[grelBook] {
		return q.Where("published", true)
	}).
		WithCount("Books").
		WithCountRel[grelBook]("Books", "pub_count", func(q contractsorm.Query[grelBook]) contractsorm.Query[grelBook] {
		return q.Where("published", true)
	}).
		Get()
	require.NoError(t, err)
	require.Len(t, usersWithBooks, 1)
	assert.Equal(t, "Alice", usersWithBooks[0].Name)
	assert.Equal(t, int64(1), usersWithBooks[0].BooksCount)
	assert.Equal(t, int64(1), usersWithBooks[0].PubCount)
	require.Len(t, usersWithBooks[0].Books, 1)
}

func TestTypedRelations_NonPanickingValidationGuards(t *testing.T) {
	h := setupGenericRelationSchema(t)
	user := &grelUser{Name: "Alice", Email: "alice@example.com"}
	require.NoError(t, h.Query[grelUser]().Create(user))

	// 1. Unknown relation name -> OrmRelationNotFound (no panic!)
	_, err := h.HasMany[grelBook](user, "DoesNotExist").GetResults()
	require.ErrorIs(t, err, errors.OrmRelationNotFound)

	err = h.HasMany[grelBook](user, "DoesNotExist").Create(&grelBook{Title: "x"})
	require.ErrorIs(t, err, errors.OrmRelationNotFound)

	// 2. Kind mismatch (Profile is HasOne, requested HasMany) -> OrmRelationKindMismatch (no panic!)
	_, err = h.HasMany[grelProfile](user, "Profile").GetResults()
	require.ErrorIs(t, err, errors.OrmRelationKindMismatch)

	// 3. Target model mismatch (Books targets grelBook, requested HasMany[grelRole]) -> OrmRelationModelMismatch (no panic!)
	_, err = h.HasMany[grelRole](user, "Books").GetResults()
	require.ErrorIs(t, err, errors.OrmRelationModelMismatch)

	// 4. Pointer generic parameter -> OrmQueryTypeMustBeStruct (no panic!)
	_, err = h.HasMany[*grelBook](user, "Books").GetResults()
	require.ErrorIs(t, err, errors.OrmQueryTypeMustBeStruct)
}

// --- Deep-Review Regression Coverage ------------------------------------------------------------

func TestMorphToGeneric_ThreeStateSafety(t *testing.T) {
	h := setupGenericRelationSchema(t)

	user := &grelUser{Name: "Alice", Email: "alice@morph.dev"}
	require.NoError(t, h.Query[grelUser]().Create(user))

	book := &grelBook{Title: "Go 1.27 Generics", Published: true}
	require.NoError(t, h.HasMany[grelBook](user, "Books").Create(book))

	// 1. Comment pointing to a registered grelBook accessed via h.MorphTo[grelUser] MUST return
	//    errors.OrmRelationModelMismatch (never scanning grel_books columns into grelUser!).
	bookComment := &grelComment{Body: "Comment on book"}
	require.NoError(t, h.MorphMany[grelComment](book, "Comments").Create(bookComment))
	require.Equal(t, "grel_books", bookComment.CommentableType)

	wrongOwner, err := h.MorphTo[grelUser](bookComment, "Commentable").GetResults()
	require.ErrorIs(t, err, errors.OrmRelationModelMismatch)
	assert.Nil(t, wrongOwner)

	rightBook, err := h.MorphTo[grelBook](bookComment, "Commentable").GetResults()
	require.NoError(t, err)
	require.NotNil(t, rightBook)
	assert.Equal(t, book.ID, rightBook.ID)
	assert.Equal(t, "Go 1.27 Generics", rightBook.Title)

	// 2. Comment with empty commentable_type = "" accessed via h.MorphTo[grelUser] returns
	//    (nil, nil) on GetResults(), (0, nil) on Count(), and (false, nil) on Exists() without SQL syntax error!
	emptyComment := &grelComment{CommentableID: 0, CommentableType: "", Body: "Orphan comment"}
	require.NoError(t, h.Query[grelComment]().Create(emptyComment))

	emptyRel := h.MorphTo[grelUser](emptyComment, "Commentable")
	gotEmpty, err := emptyRel.GetResults()
	require.NoError(t, err)
	assert.Nil(t, gotEmpty)

	emptyCount, err := emptyRel.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), emptyCount)

	emptyExists, err := emptyRel.Exists()
	require.NoError(t, err)
	assert.False(t, emptyExists)

	// 3. Comment with unknown commentable_type = "unmapped_xyz" returns errors.OrmMorphTypeUnknown
	//    even when commentable_id == 0!
	unknownComment := &grelComment{CommentableID: 0, CommentableType: "unmapped_xyz", Body: "Unknown morph"}
	unknownRel := h.MorphTo[grelUser](unknownComment, "Commentable")

	unknownOwner, err := unknownRel.GetResults()
	require.ErrorIs(t, err, errors.OrmMorphTypeUnknown)
	assert.Nil(t, unknownOwner)

	_, err = unknownRel.Count()
	require.ErrorIs(t, err, errors.OrmMorphTypeUnknown)

	_, err = unknownRel.Exists()
	require.ErrorIs(t, err, errors.OrmMorphTypeUnknown)
}

func TestTypedRelations_RelationWrapperPreservationAcrossChainers(t *testing.T) {
	h := setupGenericRelationSchema(t)

	alice := &grelUser{Name: "Alice", Email: "alice@wrap.dev"}
	bob := &grelUser{Name: "Bob", Email: "bob@wrap.dev"}
	require.NoError(t, h.Query[grelUser]().Create(alice))
	require.NoError(t, h.Query[grelUser]().Create(bob))

	// Seed Bob's book and role so we prove parent FK / pivot relation constraints never leak!
	require.NoError(t, h.HasMany[grelBook](bob, "Books").Create(&grelBook{
		Title:     "Bob Book",
		Status:    "featured",
		Published: true,
	}))

	ctx := frameworkdb.EnableQueryLog(context.Background())

	// 1. HasMany[grelBook] chained through .WithAttributes(...), .Scopes(...), .When(true, ...),
	//    .Clone(), and .WithContext(ctx) preserves FK stamping, pending WithAttributes, Inverse
	//    chaperone, and parent relation constraints on both Create and GetResults!
	chainedBooks := h.HasMany[grelBook](alice, "Books").
		WithAttributes(map[string]any{"status": "featured"}).
		Scopes(func(q contractsorm.Query[grelBook]) contractsorm.Query[grelBook] {
			return q.Where("published", true)
		}).
		When(true, func(q contractsorm.Query[grelBook]) contractsorm.Query[grelBook] {
			return q.OrderBy("id")
		}).
		Clone().
		WithContext(ctx)

	aliceFeatured := &grelBook{Title: "Alice Featured", Published: true}
	require.NoError(t, chainedBooks.Clone().Create(aliceFeatured))
	assert.Equal(t, alice.ID, aliceFeatured.UserID, "parent FK must stay stamped after Scopes/When/Clone/WithContext")
	assert.Equal(t, "featured", aliceFeatured.Status, "pending WithAttributes must survive Scopes/When/Clone/WithContext")
	assert.Same(t, alice, aliceFeatured.Author, "Inverse chaperone must survive Scopes/When/Clone/WithContext")

	// Also insert a non-matching draft book for Alice to verify Scopes + WithAttributes WHERE filtering
	require.NoError(t, h.HasMany[grelBook](alice, "Books").Create(&grelBook{
		Title:     "Alice Draft",
		Status:    "draft",
		Published: false,
	}))

	gotBooks, err := chainedBooks.GetResults()
	require.NoError(t, err)
	require.Len(t, gotBooks, 1, "must return only Alice's published featured book, excluding Bob's and Alice's draft")
	assert.Equal(t, "Alice Featured", gotBooks[0].Title)
	assert.Same(t, alice, gotBooks[0].Author)

	// 2. BelongsToMany[grelRole].WithPivot("level") chained through .Scopes(...), .When(true, ...),
	//    .Clone(), and .WithContext(ctx) preserves pivot joins, parent constraints, and pivot hydration!
	roleStaff := &grelRole{Name: "staff", Guard: "web"}
	roleOwner := &grelRole{Name: "owner", Guard: "web"}
	roleBot := &grelRole{Name: "bot", Guard: "api"}
	require.NoError(t, h.Query[grelRole]().CreatePtrs([]*grelRole{roleStaff, roleOwner, roleBot}))

	require.NoError(t, h.BelongsToMany[grelRole](alice, "Roles").AttachWithPivot(map[any]map[string]any{
		roleStaff.ID: {"active": 1, "level": 3},
		roleOwner.ID: {"active": 1, "level": 9},
		roleBot.ID:   {"active": 1, "level": 99},
	}))
	require.NoError(t, h.BelongsToMany[grelRole](bob, "Roles").AttachWithPivot(map[any]map[string]any{
		roleStaff.ID: {"active": 1, "level": 77},
	}))

	chainedRoles := h.BelongsToMany[grelRole](alice, "Roles").
		WithPivot("level").
		Scopes(func(q contractsorm.Query[grelRole]) contractsorm.Query[grelRole] {
			return q.Where("guard", "web")
		}).
		When(true, func(q contractsorm.Query[grelRole]) contractsorm.Query[grelRole] {
			return q.OrderByDesc("id")
		}).
		Clone().
		WithContext(ctx)

	assert.True(t, chainedRoles.HasPivotColumn("level"), "WithPivot column registration must survive Scopes/When/Clone/WithContext")

	gotRoles, err := chainedRoles.GetResults()
	require.NoError(t, err)
	require.Len(t, gotRoles, 2, "must return only Alice's web roles, excluding Bob's and api roles")
	assert.Equal(t, "owner", gotRoles[0].Name)
	assert.Equal(t, 9, gotRoles[0].Pivot.Level, "pivot level must be hydrated after Scopes/When/Clone/WithContext")
	assert.Equal(t, "staff", gotRoles[1].Name)
	assert.Equal(t, 3, gotRoles[1].Pivot.Level, "pivot level must belong to Alice (3), not Bob (77)")
	assert.NotEmpty(t, frameworkdb.GetQueryLog(ctx), "WithContext query log must record executed relation queries")
}

type grelRetrievedObserver struct {
	retrievedCount int
}

func (o *grelRetrievedObserver) Created(contractsorm.Event) error      { return nil }
func (o *grelRetrievedObserver) Updated(contractsorm.Event) error      { return nil }
func (o *grelRetrievedObserver) Deleted(contractsorm.Event) error      { return nil }
func (o *grelRetrievedObserver) ForceDeleted(contractsorm.Event) error { return nil }
func (o *grelRetrievedObserver) Retrieved(contractsorm.Event) error {
	o.retrievedCount++
	return nil
}

func TestModelQueryGeneric_FreshOnDeletedModelDoesNotFireRetrieved(t *testing.T) {
	h := setupGenericRelationSchema(t)

	obs := &grelRetrievedObserver{}
	observable, ok := h.EngineQuery().(contractsorm.QueryWithObserver)
	require.True(t, ok, "EngineQuery must implement QueryWithObserver")
	observable.Observe(&grelUser{}, obs)

	user := &grelUser{Name: "Ephemeral", Email: "ephemeral@fresh.dev"}
	require.NoError(t, h.Query[grelUser]().Create(user))

	// Sanity check: Fresh on existing row returns the row and fires Retrieved once.
	liveFresh, err := h.Query[grelUser]().Fresh(user)
	require.NoError(t, err)
	require.NotNil(t, liveFresh)
	assert.Equal(t, 1, obs.retrievedCount)

	// Hard-delete the row and reset the Retrieved counter.
	_, err = h.Query[grelUser]().WhereKey(user.ID).ForceDelete()
	require.NoError(t, err)
	obs.retrievedCount = 0

	// Fresh on the hard-deleted model MUST return (nil, nil) and MUST NOT fire Retrieved!
	deletedFresh, err := h.Query[grelUser]().Fresh(user)
	require.NoError(t, err)
	assert.Nil(t, deletedFresh)
	assert.Equal(t, 0, obs.retrievedCount, "Fresh on a missing/deleted row must not fire Retrieved observer event")
}

func TestGenericRelations_MorphToCrossTypeReassociateDissociateAndFluentWrapperPreservation(t *testing.T) {
	h := setupGenericRelationSchema(t)

	country := &grelCountry{Name: "EmptyLand"}
	require.NoError(t, h.Query[grelCountry]().Create(country))

	alice := &grelUser{Name: "Alice", Email: "alice@morph.dev", CountryID: country.ID}
	require.NoError(t, h.Query[grelUser]().Create(alice))

	book := &grelBook{UserID: alice.ID, Title: "Morph Book", Published: true}
	require.NoError(t, h.Query[grelBook]().Create(book))

	comment := &grelComment{
		CommentableType: "grel_books",
		CommentableID:   uint(book.ID),
		Body:            "Initially on book",
	}
	require.NoError(t, h.Query[grelComment]().Create(comment))

	// H1: Reading MorphTo[grelUser] while comment points to grel_books returns OrmRelationModelMismatch,
	//     yet Associate(alice) and Dissociate() succeed cleanly for cross-type polymorphic reassignment!
	_, err := h.MorphTo[grelUser](comment, "Commentable").GetResults()
	require.ErrorIs(t, err, errors.OrmRelationModelMismatch)

	err = h.MorphTo[grelUser](comment, "Commentable").Associate(alice)
	require.NoError(t, err)
	assert.Equal(t, "grel_users", comment.CommentableType)
	assert.Equal(t, alice.ID, comment.CommentableID)
	require.NoError(t, h.Query[grelComment]().Save(comment))

	loadedOwner, err := h.MorphTo[grelUser](comment, "Commentable").GetResults()
	require.NoError(t, err)
	require.NotNil(t, loadedOwner)
	assert.Equal(t, alice.ID, loadedOwner.ID)

	err = h.MorphTo[grelUser](comment, "Commentable").Dissociate()
	require.NoError(t, err)
	assert.Empty(t, comment.CommentableType)
	assert.Zero(t, comment.CommentableID)

	// Even when CommentableType holds a stale/unregistered morph alias, Associate(book) recovers cleanly.
	comment.CommentableType = "legacy_unregistered_morph"
	comment.CommentableID = 999
	err = h.MorphTo[grelBook](comment, "Commentable").Associate(book)
	require.NoError(t, err)
	assert.Equal(t, "grel_books", comment.CommentableType)
	assert.Equal(t, uint(book.ID), comment.CommentableID)

	// H2 (1): HasOneThrough.WithDefault preserves HasOneThroughRelation wrapper and isolates Clone().
	emptyCountry := &grelCountry{Name: "NoBooksLand"}
	require.NoError(t, h.Query[grelCountry]().Create(emptyCountry))
	hot := h.HasOneThrough[grelBook](emptyCountry, "LeadBook").WithDefault(map[string]any{"title": "Fallback Lead"})
	hotClone := hot.Clone().Where("title", "mutated_clone_only")
	require.NotNil(t, hotClone)
	fallbackLead, err := hot.GetResults()
	require.NoError(t, err)
	require.NotNil(t, fallbackLead)
	assert.Equal(t, "Fallback Lead", fallbackLead.Title)

	// Also verify Clone() isolation on non-empty HasOneThrough after WithDefault.
	liveHot := h.HasOneThrough[grelBook](country, "LeadBook").WithDefault(true)
	_ = liveHot.Clone().Where("title", "nonexistent_clone_filter")
	liveLead, err := liveHot.GetResults()
	require.NoError(t, err)
	require.NotNil(t, liveLead)
	assert.Equal(t, "Morph Book", liveLead.Title)

	// H2 (2): MorphTo.WithDefault preserves morphToRelationQuery wrapper (MorphType() stays non-empty).
	unlinkedComment := &grelComment{CommentableType: "grel_books", CommentableID: 0, Body: "Unlinked"}
	mtDefault := h.MorphTo[grelBook](unlinkedComment, "Commentable").WithDefault(map[string]any{"title": "Default Target"})
	assert.Equal(t, "commentable_type", mtDefault.MorphType())
	defaultTarget, err := mtDefault.GetResults()
	require.NoError(t, err)
	require.NotNil(t, defaultTarget)
	assert.Equal(t, "Default Target", defaultTarget.Title)

	// H2 (3) & M1: MorphToMany fluent pivot chainers preserve morphToManyRelationQuery wrapper
	//              (MorphType() + MorphPivot instantiation) and support AllRelatedIdsOf[int64]().
	tagGo := &grelTag{Name: "go"}
	tagOrm := &grelTag{Name: "orm"}
	require.NoError(t, h.Query[grelTag]().CreatePtrs([]*grelTag{tagGo, tagOrm}))
	require.NoError(t, h.MorphToMany[grelTag](book, "Tags").Attach([]any{tagGo.ID, tagOrm.ID}))

	filteredTagsRel := h.MorphToMany[grelTag](book, "Tags").
		WherePivot("tag_id", tagGo.ID).
		OrderByPivotDesc("tag_id")
	assert.Equal(t, "taggable_type", filteredTagsRel.MorphType())

	newPivot, err := filteredTagsRel.NewPivot(map[string]any{"tag_id": tagGo.ID}, false)
	require.NoError(t, err)
	require.NotNil(t, newPivot)
	assert.Equal(t, "grel_books", newPivot.Attributes()["taggable_type"])

	filteredTags, err := filteredTagsRel.GetResults()
	require.NoError(t, err)
	require.Len(t, filteredTags, 1)
	assert.Equal(t, "go", filteredTags[0].Name)

	tagIDs, err := h.MorphToMany[grelTag](book, "Tags").OrderByPivot("tag_id").AllRelatedIdsOf[int64]()
	require.NoError(t, err)
	assert.Equal(t, []int64{int64(tagGo.ID), int64(tagOrm.ID)}, tagIDs)

	// S-H4: .One().WithDefault(...) on HasMany, MorphMany, and HasManyThrough materializes defaults.
	emptyAuthor := &grelUser{Name: "NoBooks", Email: "nobooks@morph.dev", CountryID: emptyCountry.ID}
	require.NoError(t, h.Query[grelUser]().Create(emptyAuthor))

	hasManyOneDefault, err := h.HasMany[grelBook](emptyAuthor, "Books").
		One().
		WithDefault(map[string]any{"title": "HasManyOne Fallback"}).
		GetResults()
	require.NoError(t, err)
	require.NotNil(t, hasManyOneDefault)
	assert.Equal(t, "HasManyOne Fallback", hasManyOneDefault.Title)
	assert.Equal(t, emptyAuthor.ID, hasManyOneDefault.UserID)

	morphManyOneDefault, err := h.MorphMany[grelComment](emptyAuthor, "Comments").
		One().
		WithDefault(map[string]any{"body": "MorphManyOne Fallback"}).
		GetResults()
	require.NoError(t, err)
	require.NotNil(t, morphManyOneDefault)
	assert.Equal(t, "MorphManyOne Fallback", morphManyOneDefault.Body)
	assert.Equal(t, "grel_users", morphManyOneDefault.CommentableType)

	throughOneDefault, err := h.HasManyThrough[grelBook](emptyCountry, "Books").
		One().
		WithDefault(map[string]any{"title": "ThroughOne Fallback"}).
		GetResults()
	require.NoError(t, err)
	require.NotNil(t, throughOneDefault)
	assert.Equal(t, "ThroughOne Fallback", throughOneDefault.Title)

	// S-H3: tx.WithoutEvents() suppresses observer events on derived queries AND derived relation queries
	//       without mutating the parent *Tx session in place, and h.Observe returns an isolated *Tx.
	obs := &grelRetrievedObserver{}
	origH := h
	h = h.Observe(&grelUser{}, obs)
	unobservedFound, uErr := origH.Query[grelUser]().Find(alice.ID)
	require.NoError(t, uErr)
	require.NotNil(t, unobservedFound)
	assert.Equal(t, 0, obs.retrievedCount, "(*Tx).Observe must not mutate original *Tx handle")
	err = h.Transaction(func(tx *contractsorm.Tx) error {
		quietFound, qErr := tx.WithoutEvents().Query[grelUser]().Find(alice.ID)
		if qErr != nil {
			return qErr
		}
		require.NotNil(t, quietFound)
		assert.Equal(t, 0, obs.retrievedCount, "tx.WithoutEvents() must suppress Retrieved")

		quietRelOwner, rErr := tx.WithoutEvents().BelongsTo[grelUser](book, "Author").GetResults()
		if rErr != nil {
			return rErr
		}
		require.NotNil(t, quietRelOwner)
		assert.Equal(t, 0, obs.retrievedCount, "tx.WithoutEvents() must propagate to relation queries")

		normalFound, nErr := tx.Query[grelUser]().Find(alice.ID)
		if nErr != nil {
			return nErr
		}
		require.NotNil(t, normalFound)
		assert.Equal(t, 1, obs.retrievedCount, "parent tx must still fire events after tx.WithoutEvents()")
		return nil
	})
	require.NoError(t, err)
}
