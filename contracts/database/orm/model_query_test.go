package orm_test

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/gradii/framework/contracts/binding"
	"github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/contracts/database/orm"
	frameworkerrors "github.com/gradii/framework/errors"
	mocksorm "github.com/gradii/framework/mocks/database/orm"
)

type mockUser struct {
	ID   uint
	Name string
}

func (mockUser) TableName() string { return "users" }

type mockBook struct {
	ID     uint
	UserID uint
	Title  string
}

func (mockBook) TableName() string { return "books" }

func TestQuery_MockCompatibility_NoUnexpectedModelCallOnTargetOps(t *testing.T) {
	mockEngine := mocksorm.NewEngine(t)
	mockQuery := mocksorm.NewEngineQuery(t)

	mockEngine.EXPECT().NewQuery().Return(mockQuery).Once()
	mockQuery.EXPECT().Where("email", "alice@example.com").Return(mockQuery).Once()
	mockQuery.EXPECT().First(mock.AnythingOfType("*orm_test.mockUser")).RunAndReturn(func(dest any) error {
		u := dest.(*mockUser)
		u.ID = 7
		u.Name = "Alice"
		return nil
	}).Once()

	user, err := orm.Wrap(mockEngine).Query[mockUser]().Where("email", "alice@example.com").First()
	require.NoError(t, err)
	require.NotNil(t, user)
	assert.Equal(t, uint(7), user.ID)
	assert.Equal(t, "Alice", user.Name)
}

func TestQuery_MockCompatibility_BindsModelOnTargetlessTerminals(t *testing.T) {
	mockQuery := mocksorm.NewEngineQuery(t)
	mockBound := mocksorm.NewEngineQuery(t)

	mockQuery.EXPECT().Where("active", true).Return(mockQuery).Once()
	mockQuery.EXPECT().Model(mock.AnythingOfType("*orm_test.mockUser")).Return(mockBound).Once()
	mockBound.EXPECT().Count().Return(int64(12), nil).Once()

	count, err := orm.FromQuery[mockUser](mockQuery).Where("active", true).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(12), count)
}

func TestQuery_NilHandleAndNonStructTypeSafety(t *testing.T) {
	t.Run("Wrap(nil) returns nil and nil *Orm methods fail cleanly without panic", func(t *testing.T) {
		var o *orm.Orm
		assert.Nil(t, orm.Wrap(nil))
		_, err := o.Query[mockUser]().First()
		assert.ErrorIs(t, err, frameworkerrors.OrmInstanceNotInitialized)
		_, err = o.HasMany[mockBook](&mockUser{ID: 1}, "Books").Get()
		assert.ErrorIs(t, err, frameworkerrors.OrmInstanceNotInitialized)
		err = o.Transaction(func(tx *orm.Tx) error { return nil })
		assert.ErrorIs(t, err, frameworkerrors.OrmInstanceNotInitialized)
	})

	t.Run("non-struct and pointer type parameters fail cleanly with OrmQueryTypeMustBeStruct", func(t *testing.T) {
		mockEngine := mocksorm.NewEngine(t)
		o := orm.Wrap(mockEngine)

		_, err := o.Query[int]().Get()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)

		_, err = o.Query[*mockUser]().First()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)

		_, err = o.HasMany[*mockBook](&mockUser{ID: 1}, "Books").Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
	})
}

func TestQuery_FirstOrAndFindOr_TypedFallbacks(t *testing.T) {
	t.Run("FirstOr invokes typed fallback on miss", func(t *testing.T) {
		mockQuery := mocksorm.NewEngineQuery(t)
		mockQuery.EXPECT().FirstOr(mock.AnythingOfType("*orm_test.mockUser"), mock.Anything).
			RunAndReturn(func(_ any, cb func() error) error {
				return cb()
			}).Once()

		got, err := orm.FromQuery[mockUser](mockQuery).FirstOr(func() (*mockUser, error) {
			return &mockUser{ID: 99, Name: "Fallback"}, nil
		})
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, uint(99), got.ID)
	})

	t.Run("FindOr propagates callback error", func(t *testing.T) {
		sentinel := errors.New("custom miss")
		mockQuery := mocksorm.NewEngineQuery(t)
		mockQuery.EXPECT().FindOr(mock.AnythingOfType("*orm_test.mockUser"), 42, mock.Anything).
			RunAndReturn(func(_ any, _ any, cb func() error) error {
				return cb()
			}).Once()

		got, err := orm.FromQuery[mockUser](mockQuery).FindOr(42, func() (*mockUser, error) {
			return nil, sentinel
		})
		assert.ErrorIs(t, err, sentinel)
		assert.Nil(t, got)
	})
}

func TestQuery_TypedClosuresAndGenericMethods(t *testing.T) {
	mockQuery := mocksorm.NewEngineQuery(t)
	innerQuery := mocksorm.NewEngineQuery(t)

	mockQuery.EXPECT().Where(mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(arg any, _ ...any) orm.EngineQuery {
			fn := arg.(func(orm.EngineQuery) orm.EngineQuery)
			innerQuery.EXPECT().Where("role", "admin").Return(innerQuery).Once()
			assert.Same(t, innerQuery, fn(innerQuery))
			return mockQuery
		}).Once()

	mockQuery.EXPECT().When(true, mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(_ bool, cb func(orm.EngineQuery) orm.EngineQuery, _ ...func(orm.EngineQuery) orm.EngineQuery) orm.EngineQuery {
			innerQuery.EXPECT().Limit(5).Return(innerQuery).Once()
			assert.Same(t, innerQuery, cb(innerQuery))
			return mockQuery
		}).Once()

	mockQuery.EXPECT().With("Books", mock.Anything).Return(mockQuery).Once()

	relCb := orm.Rel[mockBook](func(q orm.Query[mockBook]) orm.Query[mockBook] {
		return q.Where("title", "Go")
	})
	require.NotNil(t, relCb)

	bookMock := mocksorm.NewEngineQuery(t)
	bookBound := mocksorm.NewEngineQuery(t)
	bookMock.EXPECT().Where("title", "Go").Return(bookMock).Once()
	bookMock.EXPECT().Model(mock.AnythingOfType("*orm_test.mockBook")).Return(bookBound).Once()
	assert.Same(t, bookBound, relCb(bookMock))

	rc := orm.CountOf[mockBook]("Books", "go_books_count", func(q orm.Query[mockBook]) orm.Query[mockBook] {
		return q.Where("title", "Go")
	})
	assert.Equal(t, "Books", rc.Name)
	assert.Equal(t, "go_books_count", rc.Alias)
	require.NotNil(t, rc.Callback)

	mockQuery.EXPECT().Get(mock.AnythingOfType("*[]orm_test.mockUser")).
		RunAndReturn(func(dest any, _ ...any) error {
			list := dest.(*[]mockUser)
			*list = []mockUser{{ID: 1, Name: "Admin"}}
			return nil
		}).Once()

	users, err := orm.FromQuery[mockUser](mockQuery).
		Where(func(sub orm.Query[mockUser]) orm.Query[mockUser] {
			return sub.Where("role", "admin")
		}).
		When(true, func(sub orm.Query[mockUser]) orm.Query[mockUser] {
			return sub.Limit(5)
		}).
		WithRel[mockBook]("Books", func(q orm.Query[mockBook]) orm.Query[mockBook] {
		return q.Where("title", "Go")
	}).
		Get()
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "Admin", users[0].Name)
}

func TestQuery_TransactionHandleAndTypedRelations(t *testing.T) {
	parent := &mockUser{ID: 1, Name: "Alice"}

	t.Run("Orm.Transaction exposes *orm.Tx with isolated generic Query[T]", func(t *testing.T) {
		mockEngine := mocksorm.NewEngine(t)
		txEngineQuery := mocksorm.NewEngineQuery(t)
		clonedQuery := mocksorm.NewEngineQuery(t)

		mockEngine.EXPECT().Transaction(mock.Anything).
			RunAndReturn(func(fn func(orm.EngineQuery) error) error {
				return fn(txEngineQuery)
			}).Once()
		txEngineQuery.EXPECT().Create(mock.AnythingOfType("*orm_test.mockUser")).Return(nil).Once()
		// Without QueryWithClone implemented on mock EngineQuery, Clone() falls back cleanly if needed,
		// while Query[T]() calls NewQuery/FromQuery; verify tx.Query[T]() works on mock EngineQuery:
		_ = clonedQuery

		err := orm.Wrap(mockEngine).Transaction(func(tx *orm.Tx) error {
			return tx.Query[mockUser]().Create(&mockUser{Name: "InTx"})
		})
		require.NoError(t, err)
	})

	t.Run("Orm.HasMany forwards Where + Create on mock HasManyRelation", func(t *testing.T) {
		mockEngine := mocksorm.NewEngine(t)
		relMock := mocksorm.NewHasManyRelation(t)

		mockEngine.EXPECT().Related(parent, "Books").Return(relMock).Once()
		relMock.EXPECT().Where("published", true).Return(relMock).Once()
		book := &mockBook{Title: "Typed"}
		relMock.EXPECT().Create(book).Return(nil).Once()

		err := orm.Wrap(mockEngine).HasMany[mockBook](parent, "Books").
			Where("published", true).
			Create(book)
		require.NoError(t, err)
	})

	t.Run("BelongsToManyOf forwards WherePivot + Sync on mock BelongsToManyRelation", func(t *testing.T) {
		resolver := mocksorm.NewRelationResolver(t)
		relMock := mocksorm.NewBelongsToManyRelation(t)

		resolver.EXPECT().Related(parent, "Books").Return(relMock).Once()
		relMock.EXPECT().WherePivot("active", true).Return(relMock).Once()
		relMock.EXPECT().Sync([]any{1, 2}).Return(&db.SyncResult{Attached: []any{1, 2}}, nil).Once()

		res, err := orm.BelongsToManyOf[mockBook](resolver, parent, "Books").
			WherePivot("active", true).
			Sync([]any{1, 2})
		require.NoError(t, err)
		assert.Equal(t, []any{1, 2}, res.Attached)
	})
}

type mockUserWithSlice struct {
	ID    uint
	Name  string
	Books []mockBook
}

func (mockUserWithSlice) TableName() string { return "users" }

type validatingMockRelation struct {
	orm.RelationQuery
	validatedType reflect.Type
	guarded       orm.RelationQuery
	valid         bool
}

func (v *validatingMockRelation) ValidateTypedRelation(_ []orm.RelationKind, _ string, target reflect.Type) (orm.RelationQuery, bool) {
	v.validatedType = target
	return v.guarded, v.valid
}

type builderWrappingRelation struct {
	orm.RelationQuery
	inner orm.EngineQuery
}

func (b *builderWrappingRelation) WithBuilder(next orm.EngineQuery) orm.RelationQuery {
	return &builderWrappingRelation{RelationQuery: b.RelationQuery, inner: next}
}

func (b *builderWrappingRelation) UnwrapBuilder() orm.EngineQuery {
	return b.inner
}

type sessionMockQuery struct {
	orm.EngineQuery
	sessionQuery orm.EngineQuery
	observerHit  bool
}

func (s *sessionMockQuery) NewSessionQuery() orm.EngineQuery {
	return s.sessionQuery
}

func (s *sessionMockQuery) Observe(_ any, _ orm.Observer) {
	s.observerHit = true
}

type modelTrackingQuery struct {
	orm.EngineQuery
	currentModel any
	boundType    reflect.Type
}

func (m *modelTrackingQuery) GetModel() any {
	return m.currentModel
}

func (m *modelTrackingQuery) WithTargetModel(target reflect.Type) orm.EngineQuery {
	m.boundType = target
	return m
}

type noopObserver struct{}

func (noopObserver) Retrieved(orm.Event) error     { return nil }
func (noopObserver) Creating(orm.Event) error      { return nil }
func (noopObserver) Created(orm.Event) error       { return nil }
func (noopObserver) Updating(orm.Event) error      { return nil }
func (noopObserver) Updated(orm.Event) error       { return nil }
func (noopObserver) Saving(orm.Event) error        { return nil }
func (noopObserver) Saved(orm.Event) error         { return nil }
func (noopObserver) Deleting(orm.Event) error      { return nil }
func (noopObserver) Deleted(orm.Event) error       { return nil }
func (noopObserver) ForceDeleting(orm.Event) error { return nil }
func (noopObserver) ForceDeleted(orm.Event) error  { return nil }

func TestFromQuery_RelationValidationOrder(t *testing.T) {
	t.Run("typed-nil EngineQuery returns OrmInstanceNotInitialized", func(t *testing.T) {
		var nilQuery *mocksorm.EngineQuery
		_, err := orm.FromQuery[mockUser](nilQuery).First()
		assert.ErrorIs(t, err, frameworkerrors.OrmInstanceNotInitialized)
	})

	t.Run("RelationQuery with ValidateTypedRelation runs validator even for non-struct T", func(t *testing.T) {
		baseRel := mocksorm.NewRelationQuery(t)
		guardedRel := mocksorm.NewRelationQuery(t)
		sentinel := errors.New("guarded relation mismatch")
		guardedRel.EXPECT().Count().Return(int64(0), sentinel).Once()

		vRel := &validatingMockRelation{
			RelationQuery: baseRel,
			guarded:       guardedRel,
			valid:         false,
		}

		q := orm.FromQuery[int](vRel)
		_, err := q.Count()
		assert.ErrorIs(t, err, sentinel)
		assert.Equal(t, reflect.TypeFor[int](), vRel.validatedType)
	})

	t.Run("mock RelationQuery without ValidateTypedRelation rejects non-struct T with RelationQuery wrapper", func(t *testing.T) {
		parent := &mockUser{ID: 5}
		relMock := mocksorm.NewRelationQuery(t)
		relMock.EXPECT().GetParent().Return(parent).Once()

		q := orm.FromQuery[*mockBook](relMock)
		_, isRel := q.Unwrap().(orm.RelationQuery)
		assert.True(t, isRel)
		_, err := q.First()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
	})
}

func TestMockRowPresenceFallback_NilOnUntouchedDest(t *testing.T) {
	t.Run("First returns (nil, nil) when mock leaves dest untouched or returns sql.ErrNoRows, and (&dest, nil) when populated", func(t *testing.T) {
		mockQuery := mocksorm.NewEngineQuery(t)
		mockQuery.EXPECT().First(mock.AnythingOfType("*orm_test.mockUserWithSlice")).Return(nil).Once()
		got, err := orm.FromQuery[mockUserWithSlice](mockQuery).First()
		require.NoError(t, err)
		assert.Nil(t, got)

		mockQuery.EXPECT().First(mock.AnythingOfType("*orm_test.mockUserWithSlice")).Return(sql.ErrNoRows).Once()
		got, err = orm.FromQuery[mockUserWithSlice](mockQuery).First()
		require.NoError(t, err)
		assert.Nil(t, got)

		mockQuery.EXPECT().First(mock.AnythingOfType("*orm_test.mockUserWithSlice")).RunAndReturn(func(dest any) error {
			dest.(*mockUserWithSlice).Name = "Populated"
			return nil
		}).Once()
		got, err = orm.FromQuery[mockUserWithSlice](mockQuery).First()
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, "Populated", got.Name)
	})

	t.Run("Find and Fresh return (nil, nil) on untouched dest and (&dest, nil) when populated", func(t *testing.T) {
		mockQuery := mocksorm.NewEngineQuery(t)
		mockQuery.EXPECT().Find(mock.AnythingOfType("*orm_test.mockUser"), 99).Return(nil).Once()
		got, err := orm.FromQuery[mockUser](mockQuery).Find(99)
		require.NoError(t, err)
		assert.Nil(t, got)

		mockQuery.EXPECT().Find(mock.AnythingOfType("*orm_test.mockUser"), 7).RunAndReturn(func(dest any, _ ...any) error {
			dest.(*mockUser).ID = 7
			return nil
		}).Once()
		got, err = orm.FromQuery[mockUser](mockQuery).Find(7)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, uint(7), got.ID)

		orig := &mockUser{ID: 7, Name: "Old"}
		mockQuery.EXPECT().Fresh(orig, mock.AnythingOfType("*orm_test.mockUser")).Return(nil).Once()
		freshMiss, err := orm.FromQuery[mockUser](mockQuery).Fresh(orig)
		require.NoError(t, err)
		assert.Nil(t, freshMiss)

		mockQuery.EXPECT().Fresh(orig, mock.AnythingOfType("*orm_test.mockUser")).RunAndReturn(func(_ any, dest any, _ ...string) error {
			u := dest.(*mockUser)
			u.ID = 7
			u.Name = "New"
			return nil
		}).Once()
		freshHit, err := orm.FromQuery[mockUser](mockQuery).Fresh(orig)
		require.NoError(t, err)
		require.NotNil(t, freshHit)
		assert.Equal(t, "New", freshHit.Name)
	})

	t.Run("ValueOf returns found=false when mock leaves dest zero or returns sql.ErrNoRows, and found=true when populated", func(t *testing.T) {
		mockQuery := mocksorm.NewEngineQuery(t)
		mockBound := mocksorm.NewEngineQuery(t)

		mockQuery.EXPECT().Model(mock.AnythingOfType("*orm_test.mockUser")).Return(mockBound).Times(3)
		mockBound.EXPECT().Value("name", mock.AnythingOfType("*string")).Return(nil).Once()
		val, found, err := orm.FromQuery[mockUser](mockQuery).ValueOf[string]("name")
		require.NoError(t, err)
		assert.False(t, found)
		assert.Empty(t, val)

		mockBound.EXPECT().Value("name", mock.AnythingOfType("*string")).Return(sql.ErrNoRows).Once()
		val, found, err = orm.FromQuery[mockUser](mockQuery).ValueOf[string]("name")
		require.NoError(t, err)
		assert.False(t, found)
		assert.Empty(t, val)

		mockBound.EXPECT().Value("name", mock.AnythingOfType("*string")).RunAndReturn(func(_ string, dest any) error {
			*(dest.(*string)) = "Alice"
			return nil
		}).Once()
		val, found, err = orm.FromQuery[mockUser](mockQuery).ValueOf[string]("name")
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, "Alice", val)
	})

	t.Run("Single relation GetResults and BelongsToMany FirstWhere return (nil, nil) on untouched dest", func(t *testing.T) {
		parent := &mockUser{ID: 1}
		resolver := mocksorm.NewRelationResolver(t)
		hasOneMock := mocksorm.NewHasOneRelation(t)

		resolver.EXPECT().Related(parent, "Profile").Return(hasOneMock).Times(2)
		hasOneMock.EXPECT().GetResults(mock.AnythingOfType("*orm_test.mockBook")).Return(nil).Once()
		miss, err := orm.HasOneOf[mockBook](resolver, parent, "Profile").GetResults()
		require.NoError(t, err)
		assert.Nil(t, miss)

		hasOneMock.EXPECT().GetResults(mock.AnythingOfType("*orm_test.mockBook")).RunAndReturn(func(dest any) error {
			dest.(*mockBook).ID = 11
			return nil
		}).Once()
		hit, err := orm.HasOneOf[mockBook](resolver, parent, "Profile").GetResults()
		require.NoError(t, err)
		require.NotNil(t, hit)
		assert.Equal(t, uint(11), hit.ID)

		btmMock := mocksorm.NewBelongsToManyRelation(t)
		resolver.EXPECT().Related(parent, "Books").Return(btmMock).Times(2)
		btmMock.EXPECT().FirstWhere(mock.AnythingOfType("*orm_test.mockBook"), "title", "Missing").Return(nil).Once()
		fwMiss, err := orm.BelongsToManyOf[mockBook](resolver, parent, "Books").FirstWhere("title", "Missing")
		require.NoError(t, err)
		assert.Nil(t, fwMiss)

		btmMock.EXPECT().FirstWhere(mock.AnythingOfType("*orm_test.mockBook"), "title", "Go").RunAndReturn(func(dest any, _ any, _ ...any) error {
			dest.(*mockBook).Title = "Go"
			return nil
		}).Once()
		fwHit, err := orm.BelongsToManyOf[mockBook](resolver, parent, "Books").FirstWhere("title", "Go")
		require.NoError(t, err)
		require.NotNil(t, fwHit)
		assert.Equal(t, "Go", fwHit.Title)
	})
}

func TestTargetBindConsistency_TableAndCallTimeConsumers(t *testing.T) {
	t.Run("Table('custom').Count() clears targetBind and does not invoke Model() after Table()", func(t *testing.T) {
		mockQuery := mocksorm.NewEngineQuery(t)
		tableQuery := mocksorm.NewEngineQuery(t)

		mockQuery.EXPECT().Table("custom").Return(tableQuery).Once()
		tableQuery.EXPECT().Count().Return(int64(5), nil).Once()

		cnt, err := orm.FromQuery[mockUser](mockQuery).Table("custom").Count()
		require.NoError(t, err)
		assert.Equal(t, int64(5), cnt)
	})

	t.Run("WithCount and WithAttributes bind Model() before call and clear targetBind", func(t *testing.T) {
		mockQuery := mocksorm.NewEngineQuery(t)
		boundQuery := mocksorm.NewEngineQuery(t)

		mockQuery.EXPECT().Model(mock.AnythingOfType("*orm_test.mockUser")).Return(boundQuery).Once()
		boundQuery.EXPECT().WithCount("Books").Return(boundQuery).Once()
		boundQuery.EXPECT().WithAttributes(map[string]any{"active": true}).Return(boundQuery).Once()
		boundQuery.EXPECT().Count().Return(int64(3), nil).Once()

		cnt, err := orm.FromQuery[mockUser](mockQuery).
			WithCount("Books").
			WithAttributes(map[string]any{"active": true}).
			Count()
		require.NoError(t, err)
		assert.Equal(t, int64(3), cnt)
	})
}

func TestRewrapMockRelation_PreservesTypedWritesAcrossPlainEngineQueryChain(t *testing.T) {
	parent := &mockUser{ID: 1}
	resolver := mocksorm.NewRelationResolver(t)
	relMock := mocksorm.NewHasManyRelation(t)
	filteredEngine := mocksorm.NewEngineQuery(t)

	resolver.EXPECT().Related(parent, "Books").Return(relMock).Once()
	relMock.EXPECT().Where("published", true).Return(filteredEngine).Once()
	filteredEngine.EXPECT().OrderBy("id").Return(filteredEngine).Once()
	filteredEngine.EXPECT().Count().Return(int64(4), nil).Once()

	book := &mockBook{Title: "Preserved"}
	relMock.EXPECT().Create(book).Return(nil).Once()
	relMock.EXPECT().GetParent().Return(parent).Once()

	chained := orm.HasManyOf[mockBook](resolver, parent, "Books").
		Where("published", true).
		OrderBy("id")

	cnt, err := chained.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(4), cnt)

	require.NoError(t, chained.Create(book))
	assert.Same(t, parent, chained.GetParent())
}

func TestNilReturnGuardsOnRelationChainers(t *testing.T) {
	parent := &mockUser{ID: 1}
	resolver := mocksorm.NewRelationResolver(t)

	hasOneMock := mocksorm.NewHasOneRelation(t)
	resolver.EXPECT().Related(parent, "Profile").Return(hasOneMock).Once()
	hasOneMock.EXPECT().WithDefault(true).Return(nil).Once()
	h1 := orm.HasOneOf[mockBook](resolver, parent, "Profile").WithDefault(true)
	assert.Same(t, hasOneMock, h1.Unwrap())

	hasManyMock := mocksorm.NewHasManyRelation(t)
	resolver.EXPECT().Related(parent, "Books").Return(hasManyMock).Once()
	hasManyMock.EXPECT().One().Return(nil).Once()
	hManyOne := orm.HasManyOf[mockBook](resolver, parent, "Books").One()
	assert.Same(t, hasManyMock, hManyOne.Unwrap())

	belongsToMock := mocksorm.NewBelongsToRelation(t)
	resolver.EXPECT().Related(parent, "Owner").Return(belongsToMock).Once()
	belongsToMock.EXPECT().WithDefault(true).Return(nil).Once()
	bt := orm.BelongsToOf[mockUser](resolver, parent, "Owner").WithDefault(true)
	assert.Same(t, belongsToMock, bt.Unwrap())

	btmMock := mocksorm.NewBelongsToManyRelation(t)
	resolver.EXPECT().Related(parent, "Roles").Return(btmMock).Once()
	btmMock.EXPECT().WherePivot("active", true).Return(nil).Once()
	btm := orm.Many2ManyOf[mockBook](resolver, parent, "Roles").WherePivot("active", true)
	assert.Same(t, btmMock, btm.Unwrap())

	hotMock := mocksorm.NewHasOneThroughRelation(t)
	resolver.EXPECT().Related(parent, "Car").Return(hotMock).Once()
	hotMock.EXPECT().WithDefault(true).Return(nil).Once()
	hotMock.EXPECT().WithTrashedParents().Return(nil).Once()
	hot := orm.HasOneThroughOf[mockBook](resolver, parent, "Car").WithDefault(true).WithTrashedParents()
	assert.Same(t, hotMock, hot.Unwrap())

	hmtMock := mocksorm.NewHasManyThroughRelation(t)
	resolver.EXPECT().Related(parent, "Posts").Return(hmtMock).Once()
	hmtMock.EXPECT().WithTrashedParents().Return(nil).Once()
	hmtMock.EXPECT().One().Return(nil).Once()
	hmt := orm.HasManyThroughOf[mockBook](resolver, parent, "Posts").WithTrashedParents()
	assert.Same(t, hmtMock, hmt.Unwrap())
	assert.Same(t, hmtMock, hmt.One().Unwrap())
}

func TestWhenNilCallbackAndRelationWrapperPreservation(t *testing.T) {
	t.Run("When(true, nil) and When(false, fn, nil) are safe no-ops without calling underlying EngineQuery.When", func(t *testing.T) {
		mockQuery := mocksorm.NewEngineQuery(t)
		q := orm.FromQuery[mockUser](mockQuery)

		q1 := q.When(true, nil)
		q2 := q1.When(false, func(sub orm.Query[mockUser]) orm.Query[mockUser] {
			t.Fatal("false branch must not run")
			return sub
		})
		q3 := q2.When(false, func(sub orm.Query[mockUser]) orm.Query[mockUser] {
			t.Fatal("true callback must not run")
			return sub
		}, nil)
		_ = q3

		parent := &mockUser{ID: 1}
		resolver := mocksorm.NewRelationResolver(t)
		relMock := mocksorm.NewHasManyRelation(t)
		resolver.EXPECT().Related(parent, "Books").Return(relMock).Once()

		rel := orm.HasManyOf[mockBook](resolver, parent, "Books").
			When(true, nil).
			When(false, func(sub orm.Query[mockBook]) orm.Query[mockBook] {
				t.Fatal("must not run")
				return sub
			}, nil)
		assert.Same(t, relMock, rel.Unwrap())
	})

	t.Run("RelationQuery wrapper survives inside When, Scopes, and ApplyScope", func(t *testing.T) {
		baseRel := mocksorm.NewRelationQuery(t)
		innerEngine := mocksorm.NewEngineQuery(t)
		wrapped := &builderWrappingRelation{RelationQuery: baseRel, inner: innerEngine}

		baseRel.EXPECT().When(true, mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
			RunAndReturn(func(_ bool, cb func(orm.EngineQuery) orm.EngineQuery, _ ...func(orm.EngineQuery) orm.EngineQuery) orm.EngineQuery {
				res := cb(innerEngine)
				_, isRel := res.(orm.RelationQuery)
				assert.True(t, isRel, "inner builder passed to When callback must be rewrapped as RelationQuery")
				return res
			}).Once()

		baseRel.EXPECT().Scopes(mock.Anything).
			RunAndReturn(func(funcs ...func(orm.EngineQuery) orm.EngineQuery) orm.EngineQuery {
				require.Len(t, funcs, 1)
				res := funcs[0](innerEngine)
				_, isRel := res.(orm.RelationQuery)
				assert.True(t, isRel, "inner builder passed to Scopes callback must be rewrapped as RelationQuery")
				return res
			}).Once()

		baseRel.EXPECT().ApplyScope("published", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
			RunAndReturn(func(_ string, cb func(orm.EngineQuery) orm.EngineQuery) orm.EngineQuery {
				res := cb(innerEngine)
				_, isRel := res.(orm.RelationQuery)
				assert.True(t, isRel, "inner builder passed to ApplyScope callback must be rewrapped as RelationQuery")
				return res
			}).Once()

		q := orm.FromQuery[mockBook](wrapped).
			When(true, func(sub orm.Query[mockBook]) orm.Query[mockBook] { return sub }).
			Scopes(func(sub orm.Query[mockBook]) orm.Query[mockBook] { return sub }).
			ApplyScope("published", func(sub orm.Query[mockBook]) orm.Query[mockBook] { return sub })
		_, isRel := q.Unwrap().(orm.RelationQuery)
		assert.True(t, isRel)
	})
}

func TestTxSessionIsolationPanicRecoveryAndErgonomics(t *testing.T) {
	t.Run("NewTx unwraps RelationQuery and (*Tx).Query / Resolver use QueryWithSession", func(t *testing.T) {
		dirtyTx := mocksorm.NewEngineQuery(t)
		freshSession1 := mocksorm.NewEngineQuery(t)
		freshSession2 := mocksorm.NewEngineQuery(t)

		sess := &sessionMockQuery{EngineQuery: dirtyTx, sessionQuery: freshSession1}
		relWrap := &builderWrappingRelation{RelationQuery: mocksorm.NewRelationQuery(t), inner: sess}

		tx := orm.NewTx(relWrap)
		require.NotNil(t, tx)
		assert.Same(t, sess, tx.Unwrap())

		freshSession1.EXPECT().Create(mock.AnythingOfType("*orm_test.mockUser")).Return(nil).Once()
		require.NoError(t, tx.Query[mockUser]().Create(&mockUser{Name: "Isolated"}))

		sess.sessionQuery = freshSession2
		relMock := mocksorm.NewHasManyRelation(t)
		parent := &mockUser{ID: 1}
		freshSession2.EXPECT().Related(parent, "Books").Return(relMock).Once()
		gotRel := orm.HasManyOf[mockBook](tx.Resolver(), parent, "Books")
		assert.Same(t, relMock, gotRel.Unwrap())

		obsSession := &sessionMockQuery{EngineQuery: dirtyTx}
		sess.sessionQuery = obsSession
		observedTx := tx.Observe(&mockUser{}, noopObserver{})
		assert.False(t, sess.observerHit, "root session must not be mutated in place by (*Tx).Observe")
		assert.True(t, obsSession.observerHit, "derived session must receive observer registration")
		assert.Same(t, obsSession, observedTx.Unwrap())
	})

	t.Run("(*Tx).Transaction recovers panic into errors.DatabaseTransactionPanic and rolls back savepoint", func(t *testing.T) {
		outerMock := mocksorm.NewEngineQuery(t)
		subMock := mocksorm.NewEngineQuery(t)

		outerMock.EXPECT().BeginTransaction().Return(subMock, nil).Once()
		subMock.EXPECT().Rollback().Return(nil).Once()

		tx := orm.NewTx(outerMock)
		err := tx.Transaction(func(_ *orm.Tx) error {
			panic("boom in savepoint")
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, frameworkerrors.DatabaseTransactionPanic)
		assert.Contains(t, err.Error(), "boom in savepoint")
	})

	t.Run("(*Tx).Transaction joins rollback error on panic and returns rollback error on callback failure", func(t *testing.T) {
		outerMock := mocksorm.NewEngineQuery(t)
		subMock := mocksorm.NewEngineQuery(t)
		rbErr := errors.New("rollback failed")
		txErr := errors.New("query failed")

		outerMock.EXPECT().BeginTransaction().Return(subMock, nil).Times(2)
		subMock.EXPECT().Rollback().Return(rbErr).Times(2)

		tx := orm.NewTx(outerMock)
		err := tx.Transaction(func(_ *orm.Tx) error {
			panic("kaboom")
		})
		assert.ErrorIs(t, err, frameworkerrors.DatabaseTransactionPanic)
		assert.ErrorIs(t, err, rbErr)

		err = tx.Transaction(func(_ *orm.Tx) error {
			return txErr
		})
		assert.ErrorIs(t, err, rbErr)
	})

	t.Run("(*Tx).WithoutEvents, WithoutTimestamps, and AllRelatedIdsOf", func(t *testing.T) {
		txMock := mocksorm.NewEngineQuery(t)
		quietMock := mocksorm.NewEngineQuery(t)
		noTsMock := mocksorm.NewEngineQuery(t)

		txMock.EXPECT().WithoutEvents().Return(quietMock).Once()
		txMock.EXPECT().WithoutTimestamps().Return(noTsMock).Once()

		tx := orm.NewTx(txMock)
		quietTx := tx.WithoutEvents()
		assert.Same(t, quietMock, quietTx.Unwrap())

		noTsTx := tx.WithoutTimestamps()
		assert.Same(t, noTsMock, noTsTx.Unwrap())
		assert.Same(t, txMock, tx.Unwrap(), "original Tx handle must remain untouched")

		resolver := mocksorm.NewRelationResolver(t)
		btmMock := mocksorm.NewBelongsToManyRelation(t)
		parent := &mockUser{ID: 1}
		resolver.EXPECT().Related(parent, "Roles").Return(btmMock).Once()
		btmMock.EXPECT().AllRelatedIds(mock.AnythingOfType("*[]uint")).RunAndReturn(func(dest any) error {
			*(dest.(*[]uint)) = []uint{10, 20}
			return nil
		}).Once()

		aliasQuery := orm.Many2ManyOf[mockBook](resolver, parent, "Roles")
		ids, err := aliasQuery.AllRelatedIdsOf[uint]()
		require.NoError(t, err)
		assert.Equal(t, []uint{10, 20}, ids)
	})
}

func TestSubqueryClosuresAndContainerAdaptation(t *testing.T) {
	mockQuery := mocksorm.NewEngineQuery(t)

	// 1. 3-arg Where RHS subquery closure receiving a fresh builder with GetModel() == nil binds T via FromQuery[T].
	mockQuery.EXPECT().Where("id", "=", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(_ any, args ...any) orm.EngineQuery {
			require.Len(t, args, 2)
			fn := args[1].(func(orm.EngineQuery) orm.EngineQuery)
			freshSub := &modelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), currentModel: nil}
			freshSub.EngineQuery.(*mocksorm.EngineQuery).EXPECT().Select("id").Return(freshSub).Once()
			res := fn(freshSub)
			assert.Same(t, freshSub, res)
			assert.Equal(t, reflect.TypeFor[mockUser](), freshSub.boundType)
			return mockQuery
		}).Once()

	// 2. 1-arg nested Where receiving builder with GetModel() != nil preserves pointer identity without WithTargetModel.
	existingModel := &mockUser{ID: 1}
	mockQuery.EXPECT().Where(mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(query any, _ ...any) orm.EngineQuery {
			fn := query.(func(orm.EngineQuery) orm.EngineQuery)
			nestedSub := &modelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), currentModel: existingModel}
			nestedSub.EngineQuery.(*mocksorm.EngineQuery).EXPECT().Where("name", "Alice").Return(nestedSub).Once()
			res := fn(nestedSub)
			assert.Same(t, nestedSub, res)
			assert.Nil(t, nestedSub.boundType, "nested 1-arg Where must not rebind target model when GetModel() != nil")
			return mockQuery
		}).Once()

	// 3. Map and [][]any subquery closures are adapted on clones without mutating caller containers.
	subFn := func(sub orm.Query[mockUser]) orm.Query[mockUser] {
		return sub.Select("id")
	}
	callerMap := map[string]any{"id": subFn, "name": "Alice"}
	callerPairs := [][]any{{"id", "=", subFn}}

	mockQuery.EXPECT().Where(mock.Anything).RunAndReturn(func(arg any, _ ...any) orm.EngineQuery {
		m := arg.(map[string]any)
		_, ok := m["id"].(func(orm.EngineQuery) orm.EngineQuery)
		assert.True(t, ok)
		return mockQuery
	}).Once()
	mockQuery.EXPECT().Where(mock.Anything).RunAndReturn(func(arg any, _ ...any) orm.EngineQuery {
		pairs := arg.([][]any)
		_, ok := pairs[0][2].(func(orm.EngineQuery) orm.EngineQuery)
		assert.True(t, ok)
		return mockQuery
	}).Once()
	mockQuery.EXPECT().WhereIn("id", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).Return(mockQuery).Once()
	mockQuery.EXPECT().SelectSub(mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery"), "max_id").Return(mockQuery).Once()

	_ = orm.FromQuery[mockUser](mockQuery).
		Where("id", "=", subFn).
		Where(func(sub orm.Query[mockUser]) orm.Query[mockUser] {
			return sub.Where("name", "Alice")
		}).
		Where(callerMap).
		Where(callerPairs).
		WhereIn("id", subFn).
		SelectSub(subFn, "max_id")

	// Verify caller containers were not mutated in place.
	_, stillTypedInMap := callerMap["id"].(func(orm.Query[mockUser]) orm.Query[mockUser])
	assert.True(t, stillTypedInMap)
	_, stillTypedInPairs := callerPairs[0][2].(func(orm.Query[mockUser]) orm.Query[mockUser])
	assert.True(t, stillTypedInPairs)

	// Cross-model generic closure adaptation (e.g. func(Query[mockBook]) Query[mockBook] passed to Query[mockUser]).
	crossBookFn := func(sub orm.Query[mockBook]) orm.Query[mockBook] {
		return sub.Select("user_id")
	}
	mockCross := mocksorm.NewEngineQuery(t)
	mockCross.EXPECT().WhereIn("id", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(_ any, values any) orm.EngineQuery {
			fn := values.(func(orm.EngineQuery) orm.EngineQuery)
			freshSub := &modelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), currentModel: nil}
			freshSub.EngineQuery.(*mocksorm.EngineQuery).EXPECT().Select("user_id").Return(freshSub).Once()
			res := fn(freshSub)
			assert.Same(t, freshSub, res)
			assert.Equal(t, reflect.TypeFor[mockBook](), freshSub.boundType)
			return mockCross
		}).Once()
	mockCross.EXPECT().Having("count(*) >= ?", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(_ any, args ...any) orm.EngineQuery {
			require.Len(t, args, 1)
			fn := args[0].(func(orm.EngineQuery) orm.EngineQuery)
			freshSub := &modelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), currentModel: nil}
			freshSub.EngineQuery.(*mocksorm.EngineQuery).EXPECT().Select("user_id").Return(freshSub).Once()
			res := fn(freshSub)
			assert.Same(t, freshSub, res)
			assert.Equal(t, reflect.TypeFor[mockBook](), freshSub.boundType)
			return mockCross
		}).Once()

	_ = orm.FromQuery[mockUser](mockCross).
		WhereIn("id", crossBookFn).
		Having("count(*) >= ?", crossBookFn)

	// WithRel[*mockBook] rejects non-struct type argument eagerly even without a callback.
	_, err := orm.FromQuery[mockUser](mocksorm.NewEngineQuery(t)).WithRel[*mockBook]("Books").Get()
	require.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
}

func TestErrEngineQuery_CursorAndRelationCompleteness(t *testing.T) {
	var nilOrm *orm.Orm
	q := nilOrm.Query[mockUser]()

	ch := q.Cursor()
	var rows []db.Row
	for row := range ch {
		rows = append(rows, row)
	}
	require.Len(t, rows, 1)
	assert.ErrorIs(t, rows[0].Err(), frameworkerrors.OrmInstanceNotInitialized)
	var dst mockUser
	assert.ErrorIs(t, rows[0].Scan(&dst), frameworkerrors.OrmInstanceNotInitialized)

	rw := q.Unwrap().Relation(&mockUser{ID: 1}, "Books")
	require.NotNil(t, rw)
	assert.ErrorIs(t, rw.Save(&mockBook{}), frameworkerrors.OrmInstanceNotInitialized)
	assert.ErrorIs(t, rw.Associate(&mockUser{}), frameworkerrors.OrmInstanceNotInitialized)
	_, err := rw.Sync([]any{1})
	assert.ErrorIs(t, err, frameworkerrors.OrmInstanceNotInitialized)

	// Compile-time check for all L1 exported relation query type aliases.
	_ = orm.Many2ManyQuery[mockBook](orm.BelongsToManyQuery[mockBook]{})
	_ = orm.MorphOneQuery[mockBook](orm.HasOneQuery[mockBook]{})
	_ = orm.MorphManyQuery[mockBook](orm.HasManyQuery[mockBook]{})
	_ = orm.MorphToQuery[mockUser](orm.BelongsToQuery[mockUser]{})
	_ = orm.MorphToManyQuery[mockBook](orm.BelongsToManyQuery[mockBook]{})
	_ = orm.MorphedByManyQuery[mockBook](orm.BelongsToManyQuery[mockBook]{})
}

type cloningModelTrackingQuery struct {
	orm.EngineQuery
	currentModel any
	boundType    reflect.Type
	nextClone    *cloningModelTrackingQuery
}

func (m *cloningModelTrackingQuery) GetModel() any {
	return m.currentModel
}

func (m *cloningModelTrackingQuery) WithTargetModel(target reflect.Type) orm.EngineQuery {
	if m.nextClone != nil {
		m.nextClone.boundType = target
		return m.nextClone
	}
	cp := &cloningModelTrackingQuery{
		EngineQuery:  m.EngineQuery,
		currentModel: reflect.New(target).Interface(),
		boundType:    target,
	}
	return cp
}

func TestVoidSubqueryClosuresAndCrossModelInitSubquery(t *testing.T) {
	mockQuery := mocksorm.NewEngineQuery(t)

	// 1. Same-model void closure with GetModel() == nil clones via FromQuery[T] and returns the cloned builder.
	mockQuery.EXPECT().Where("id", "=", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(_ any, args ...any) orm.EngineQuery {
			require.Len(t, args, 2)
			fn := args[1].(func(orm.EngineQuery) orm.EngineQuery)
			clonedEngine := mocksorm.NewEngineQuery(t)
			cloned := &cloningModelTrackingQuery{EngineQuery: clonedEngine}
			orig := &cloningModelTrackingQuery{
				EngineQuery:  mocksorm.NewEngineQuery(t),
				currentModel: nil,
				nextClone:    cloned,
			}
			clonedEngine.EXPECT().Select("id").Return(cloned).Once()

			res := fn(orig)
			assert.Same(t, cloned, res, "void closure must return the cloned builder produced by WithTargetModel")
			assert.Equal(t, reflect.TypeFor[mockUser](), cloned.boundType)
			return mockQuery
		}).Once()

	// 2. Same-model void closure with GetModel() != nil (1-arg nested Where) mutates inner directly without cloning.
	mockQuery.EXPECT().Where(mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(arg any, _ ...any) orm.EngineQuery {
			fn := arg.(func(orm.EngineQuery) orm.EngineQuery)
			innerEngine := mocksorm.NewEngineQuery(t)
			nested := &cloningModelTrackingQuery{
				EngineQuery:  innerEngine,
				currentModel: &mockUser{ID: 1},
			}
			innerEngine.EXPECT().Where("name", "Bob").Return(nested).Once()

			res := fn(nested)
			assert.Same(t, nested, res)
			assert.Nil(t, nested.boundType)
			return mockQuery
		}).Once()

	// 3. Cross-model void closure unconditionally binds target model U even when inner.GetModel() != nil.
	mockQuery.EXPECT().WhereIn("id", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
		RunAndReturn(func(_ any, values any) orm.EngineQuery {
			fn := values.(func(orm.EngineQuery) orm.EngineQuery)
			clonedBookEngine := mocksorm.NewEngineQuery(t)
			clonedBook := &cloningModelTrackingQuery{EngineQuery: clonedBookEngine}
			outerWithModel := &cloningModelTrackingQuery{
				EngineQuery:  mocksorm.NewEngineQuery(t),
				currentModel: &mockUser{ID: 1},
				nextClone:    clonedBook,
			}
			clonedBookEngine.EXPECT().Select("user_id").Return(clonedBook).Once()

			res := fn(outerWithModel)
			assert.Same(t, clonedBook, res, "cross-model void closure must bind mockBook via FromQuery[mockBook] and return the clone")
			assert.Equal(t, reflect.TypeFor[mockBook](), clonedBook.boundType)
			return mockQuery
		}).Once()

	// 4. Typed-nil void closures preserve (func(orm.EngineQuery))(nil).
	var nilSameVoid func(orm.Query[mockUser])
	var nilCrossVoid func(orm.Query[mockBook])
	mockQuery.EXPECT().Where(mock.AnythingOfType("func(orm.EngineQuery)")).
		RunAndReturn(func(arg any, _ ...any) orm.EngineQuery {
			fn := arg.(func(orm.EngineQuery))
			assert.Nil(t, fn)
			return mockQuery
		}).Times(2)

	_ = orm.FromQuery[mockUser](mockQuery).
		Where("id", "=", func(sub orm.Query[mockUser]) {
			sub.Select("id")
		}).
		Where(func(sub orm.Query[mockUser]) {
			sub.Where("name", "Bob")
		}).
		WhereIn("id", func(sub orm.Query[mockBook]) {
			sub.Select("user_id")
		}).
		Where(nilSameVoid).
		Where(nilCrossVoid)
}

func TestDirectTypedRelationAndJoinClosures(t *testing.T) {
	t.Run("MorphRel, Rel, and CountOf handle typed callbacks and non-struct type arguments", func(t *testing.T) {
		assert.Nil(t, orm.MorphRel[mockBook](nil))
		assert.Nil(t, orm.Rel[mockBook](nil))

		morphCb := orm.MorphRel[mockBook](func(q orm.Query[mockBook], morphType string) orm.Query[mockBook] {
			return q.Where("morph_type", morphType)
		})
		require.NotNil(t, morphCb)
		bookEngine := mocksorm.NewEngineQuery(t)
		bookBound := mocksorm.NewEngineQuery(t)
		bookEngine.EXPECT().Where("morph_type", "books").Return(bookEngine).Once()
		bookEngine.EXPECT().Model(mock.AnythingOfType("*orm_test.mockBook")).Return(bookBound).Once()
		assert.Same(t, bookBound, morphCb(bookEngine, "books"))

		badRel := orm.Rel[*mockBook](func(_ orm.Query[*mockBook]) orm.Query[*mockBook] {
			return orm.Query[*mockBook]{}
		})
		_, err := badRel(mocksorm.NewEngineQuery(t)).Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)

		badMorph := orm.MorphRel[*mockBook](func(_ orm.Query[*mockBook], _ string) orm.Query[*mockBook] {
			return orm.Query[*mockBook]{}
		})
		_, err = badMorph(mocksorm.NewEngineQuery(t), "books").Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)

		badCount := orm.CountOf[*mockBook]("Books", "cnt", nil)
		require.NotNil(t, badCount.Callback)
		_, err = badCount.Callback(mocksorm.NewEngineQuery(t)).Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
	})

	t.Run("Query[T] adapts direct typed closures across With, WhereHas, WhereHasMorph, WhereRelation, WithAggregate, Load, and Join", func(t *testing.T) {
		mockQuery := mocksorm.NewEngineQuery(t)
		boundQuery := mocksorm.NewEngineQuery(t)

		// With("Books", func(Query[mockBook]) Query[mockBook])
		mockQuery.EXPECT().With("Books", mock.Anything).
			RunAndReturn(func(args ...any) orm.EngineQuery {
				cb, ok := args[1].(orm.RelationCallback)
				assert.True(t, ok)
				sub := &cloningModelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t)}
				subClone := &cloningModelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t)}
				sub.nextClone = subClone
				subClone.EngineQuery.(*mocksorm.EngineQuery).EXPECT().Where("title", "Go").Return(subClone).Once()
				res := cb(sub)
				assert.Same(t, subClone, res)
				assert.Equal(t, reflect.TypeFor[mockBook](), subClone.boundType)
				return mockQuery
			}).Once()

		// WithOnly(map[string]func(Query[mockBook])) & copy-on-write map[string]any / []any
		typedMap := map[string]func(orm.Query[mockBook]){
			"Books": func(sub orm.Query[mockBook]) {
				sub.Where("published", true)
			},
		}
		mockQuery.EXPECT().WithOnly(mock.AnythingOfType("map[string]orm.RelationCallback")).
			RunAndReturn(func(args ...any) orm.EngineQuery {
				m := args[0].(map[string]orm.RelationCallback)
				cb := m["Books"]
				require.NotNil(t, cb)
				subCloneEngine := mocksorm.NewEngineQuery(t)
				subClone := &cloningModelTrackingQuery{EngineQuery: subCloneEngine}
				sub := &cloningModelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), nextClone: subClone}
				subCloneEngine.EXPECT().Where("published", true).Return(subClone).Once()
				assert.Same(t, subClone, cb(sub))
				return mockQuery
			}).Once()

		var nilRelFn func(orm.Query[mockBook]) orm.Query[mockBook]
		mockQuery.EXPECT().With("Books", nil).Return(mockQuery).Once()

		// WhereHas with void typed closure + operator/count
		mockQuery.EXPECT().WhereHas("Books", mock.AnythingOfType("orm.RelationCallback"), ">=", 2).
			RunAndReturn(func(_ string, args ...any) orm.EngineQuery {
				cb := args[0].(orm.RelationCallback)
				subCloneEngine := mocksorm.NewEngineQuery(t)
				subClone := &cloningModelTrackingQuery{EngineQuery: subCloneEngine}
				sub := &cloningModelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), nextClone: subClone}
				subCloneEngine.EXPECT().Where("active", true).Return(subClone).Once()
				assert.Same(t, subClone, cb(sub))
				return mockQuery
			}).Once()

		// WhereHasMorph with direct 2-arg returning and void closures
		morphTypes := []any{&mockBook{}}
		mockQuery.EXPECT().WhereHasMorph("Commentable", morphTypes, mock.AnythingOfType("orm.MorphRelationCallback")).
			RunAndReturn(func(_ string, _ []any, args ...any) orm.EngineQuery {
				mcb := args[0].(orm.MorphRelationCallback)
				subCloneEngine := mocksorm.NewEngineQuery(t)
				subClone := &cloningModelTrackingQuery{EngineQuery: subCloneEngine}
				sub := &cloningModelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), nextClone: subClone}
				subCloneEngine.EXPECT().Where("type", "books").Return(subClone).Once()
				assert.Same(t, subClone, mcb(sub, "books"))
				return mockQuery
			}).Once()

		mockQuery.EXPECT().OrWhereHasMorph("Commentable", morphTypes, mock.AnythingOfType("orm.MorphRelationCallback")).
			RunAndReturn(func(_ string, _ []any, args ...any) orm.EngineQuery {
				mcb := args[0].(orm.MorphRelationCallback)
				subCloneEngine := mocksorm.NewEngineQuery(t)
				subClone := &cloningModelTrackingQuery{EngineQuery: subCloneEngine}
				sub := &cloningModelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), nextClone: subClone}
				subCloneEngine.EXPECT().Where("kind", "books").Return(subClone).Once()
				assert.Same(t, subClone, mcb(sub, "books"))
				return mockQuery
			}).Once()

		// WhereRelation with direct callback and typed-nil callback
		mockQuery.EXPECT().WhereRelation("Books", mock.AnythingOfType("orm.RelationCallback")).Return(mockQuery).Once()
		mockQuery.EXPECT().OrWhereRelation("Books", mock.AnythingOfType("orm.RelationCallback")).
			RunAndReturn(func(_ string, col any, _ ...any) orm.EngineQuery {
				cb, ok := col.(orm.RelationCallback)
				assert.True(t, ok)
				assert.Nil(t, cb)
				return mockQuery
			}).Once()

		// Join with void cross-model closure
		mockQuery.EXPECT().Join("books", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).
			RunAndReturn(func(_ string, args ...any) orm.EngineQuery {
				fn := args[0].(func(orm.EngineQuery) orm.EngineQuery)
				joinCloneEngine := mocksorm.NewEngineQuery(t)
				joinClone := &cloningModelTrackingQuery{EngineQuery: joinCloneEngine}
				joinRaw := &cloningModelTrackingQuery{EngineQuery: mocksorm.NewEngineQuery(t), nextClone: joinClone}
				joinCloneEngine.EXPECT().WhereColumn("users.id", "books.user_id").Return(joinClone).Once()
				assert.Same(t, joinClone, fn(joinRaw))
				return mockQuery
			}).Once()

		// WithMax binds target model first and adapts callback
		mockQuery.EXPECT().Model(mock.AnythingOfType("*orm_test.mockUser")).Return(boundQuery).Once()
		boundQuery.EXPECT().WithMax("Books", "id", mock.AnythingOfType("orm.RelationCallback")).Return(boundQuery).Once()

		q := orm.FromQuery[mockUser](mockQuery).
			With("Books", func(sub orm.Query[mockBook]) orm.Query[mockBook] {
				return sub.Where("title", "Go")
			}).
			WithOnly(typedMap).
			With("Books", nilRelFn).
			WhereHas("Books", func(sub orm.Query[mockBook]) {
				sub.Where("active", true)
			}, ">=", 2).
			WhereHasMorph("Commentable", morphTypes, func(sub orm.Query[mockBook], mt string) orm.Query[mockBook] {
				return sub.Where("type", mt)
			}).
			OrWhereHasMorph("Commentable", morphTypes, func(sub orm.Query[mockBook], mt string) {
				sub.Where("kind", mt)
			}).
			WhereRelation("Books", func(sub orm.Query[mockBook]) orm.Query[mockBook] {
				return sub.Where("title", "Go")
			}).
			OrWhereRelation("Books", nilRelFn).
			Join("books", func(j orm.Query[mockBook]) {
				j.WhereColumn("users.id", "books.user_id")
			}).
			WithMax("Books", "id", func(sub orm.Query[mockBook]) orm.Query[mockBook] {
				return sub.Where("active", true)
			})

		// Load / LoadMorph / LoadMorphCount copy-on-write adaptation
		u := &mockUser{ID: 1}
		boundQuery.EXPECT().Load(u, "Books", mock.AnythingOfType("orm.RelationCallback")).Return(nil).Once()
		require.NoError(t, q.Load(u, "Books", func(sub orm.Query[mockBook]) {
			sub.Where("active", true)
		}))

		morphMap := map[string]any{
			"book": map[string]func(orm.Query[mockBook]) orm.Query[mockBook]{
				"Author": func(sub orm.Query[mockBook]) orm.Query[mockBook] {
					return sub.Where("active", true)
				},
			},
		}
		boundQuery.EXPECT().LoadMorph(u, "Commentable", mock.Anything).
			RunAndReturn(func(_ any, _ string, m map[string]any) error {
				_, ok := m["book"].(map[string]orm.RelationCallback)
				assert.True(t, ok)
				return nil
			}).Once()
		boundQuery.EXPECT().LoadMorphCount(u, "Commentable", mock.Anything).
			RunAndReturn(func(_ any, _ string, m map[string]any) error {
				_, ok := m["book"].(map[string]orm.RelationCallback)
				assert.True(t, ok)
				return nil
			}).Once()
		require.NoError(t, q.LoadMorph(u, "Commentable", morphMap))
		require.NoError(t, q.LoadMorphCount(u, "Commentable", morphMap))
		_, stillOriginal := morphMap["book"].(map[string]func(orm.Query[mockBook]) orm.Query[mockBook])
		assert.True(t, stillOriginal, "caller morphMap must not be mutated in place")
	})

	t.Run("relationChain adapts direct typed closures and Join closures", func(t *testing.T) {
		parent := &mockUser{ID: 1}
		resolver := mocksorm.NewRelationResolver(t)
		relMock := mocksorm.NewHasManyRelation(t)

		resolver.EXPECT().Related(parent, "Books").Return(relMock).Once()
		relMock.EXPECT().With("Author", mock.AnythingOfType("orm.RelationCallback")).Return(relMock).Once()
		relMock.EXPECT().WhereHas("Author", mock.AnythingOfType("orm.RelationCallback")).Return(relMock).Once()
		relMock.EXPECT().Join("users", mock.AnythingOfType("func(orm.EngineQuery) orm.EngineQuery")).Return(relMock).Once()

		rel := orm.HasManyOf[mockBook](resolver, parent, "Books").
			With("Author", func(sub orm.Query[mockUser]) orm.Query[mockUser] {
				return sub.Where("Name", "Alice")
			}).
			WhereHas("Author", func(sub orm.Query[mockUser]) {
				sub.Where("Name", "Alice")
			}).
			Join("users", func(j orm.Query[mockUser]) {
				j.WhereColumn("books.user_id", "users.id")
			})
		assert.Same(t, relMock, rel.Unwrap())
	})

	t.Run("all *Rel generic methods eagerly reject non-struct type parameters before checking nil callbacks", func(t *testing.T) {
		base := orm.FromQuery[mockUser](mocksorm.NewEngineQuery(t))

		_, err := base.WhereHasRel[*mockBook]("Books", nil).Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = base.OrWhereHasRel[*mockBook]("Books", nil).Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = base.WhereDoesntHaveRel[*mockBook]("Books").Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = base.OrWhereDoesntHaveRel[*mockBook]("Books").Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = base.WithCountRel[*mockBook]("Books", "cnt", nil).Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = base.WithWhereHasRel[*mockBook]("Books").Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)

		parent := &mockUser{ID: 1}
		resolver := mocksorm.NewRelationResolver(t)
		relMock := mocksorm.NewHasManyRelation(t)
		resolver.EXPECT().Related(parent, "Books").Return(relMock).Once()
		relMock.EXPECT().GetParent().Return(parent).Times(6)

		rel := orm.HasManyOf[mockBook](resolver, parent, "Books")
		_, err = rel.WhereHasRel[*mockUser]("Author", nil).Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = rel.OrWhereHasRel[*mockUser]("Author", nil).Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = rel.WhereDoesntHaveRel[*mockUser]("Author").Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = rel.OrWhereDoesntHaveRel[*mockUser]("Author").Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = rel.WithCountRel[*mockUser]("Author", "cnt", nil).Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
		_, err = rel.WithWhereHasRel[*mockUser]("Author").Count()
		assert.ErrorIs(t, err, frameworkerrors.OrmQueryTypeMustBeStruct)
	})
}

func TestTxWithoutEvents_SessionIsolation(t *testing.T) {
	// Root session query must NOT have WithoutEvents or WithoutTimestamps called directly when QueryWithSession is supported.
	rootEngine := mocksorm.NewEngineQuery(t)
	freshSession := mocksorm.NewEngineQuery(t)
	quietSession := mocksorm.NewEngineQuery(t)

	sess := &sessionMockQuery{EngineQuery: rootEngine, sessionQuery: freshSession}
	tx := orm.NewTx(sess)

	freshSession.EXPECT().WithoutEvents().Return(quietSession).Once()
	quietTx := tx.WithoutEvents()
	require.NotNil(t, quietTx)
	assert.Same(t, quietSession, quietTx.Unwrap())
	assert.Same(t, sess, tx.Unwrap(), "original Tx handle must remain bound to its untouched session")

	// WithoutTimestamps follows the same isolated session derivation.
	freshSessionTs := mocksorm.NewEngineQuery(t)
	noTsSession := mocksorm.NewEngineQuery(t)
	sess.sessionQuery = freshSessionTs
	freshSessionTs.EXPECT().WithoutTimestamps().Return(noTsSession).Once()
	noTsTx := tx.WithoutTimestamps()
	require.NotNil(t, noTsTx)
	assert.Same(t, noTsSession, noTsTx.Unwrap())
	assert.Same(t, sess, tx.Unwrap(), "original Tx handle must remain bound to its untouched session")

	// When base.WithoutEvents() or base.WithoutTimestamps() returns nil, NewTx(base) is returned rather than the original tx.
	freshSession2 := mocksorm.NewEngineQuery(t)
	sess.sessionQuery = freshSession2
	freshSession2.EXPECT().WithoutEvents().Return(nil).Once()
	fallbackTx := tx.WithoutEvents()
	require.NotNil(t, fallbackTx)
	assert.Same(t, freshSession2, fallbackTx.Unwrap())

	freshSession3 := mocksorm.NewEngineQuery(t)
	sess.sessionQuery = freshSession3
	freshSession3.EXPECT().WithoutTimestamps().Return(nil).Once()
	fallbackNoTsTx := tx.WithoutTimestamps()
	require.NotNil(t, fallbackNoTsTx)
	assert.Same(t, freshSession3, fallbackNoTsTx.Unwrap())

	// Scoped *Orm chaining preserves WithoutTouching, WithoutEvents, and WithoutTimestamps across Connection, WithContext, and Transaction.
	engineMock := mocksorm.NewEngine(t)
	connMock := mocksorm.NewEngine(t)
	ctxMock := mocksorm.NewEngine(t)
	q1 := mocksorm.NewEngineQuery(t)
	q2 := mocksorm.NewEngineQuery(t)
	q3 := mocksorm.NewEngineQuery(t)
	q4 := mocksorm.NewEngineQuery(t)

	engineMock.EXPECT().Connection("analytics").Return(connMock).Once()
	connMock.EXPECT().WithContext(mock.Anything).Return(ctxMock).Once()
	ctxMock.EXPECT().NewQuery().Return(q1).Once()
	q1.EXPECT().WithoutTouching().Return(q2).Once()
	q2.EXPECT().WithoutEvents().Return(q3).Once()
	q3.EXPECT().WithoutTimestamps().Return(q4).Once()

	handle := orm.Wrap(engineMock)
	scoped := handle.WithoutTouching().WithoutEvents().WithoutTimestamps().Connection("analytics").WithContext(t.Context())
	gotQ := scoped.Query[mockUser]()
	assert.Same(t, q4, gotQ. Tx().Unwrap())
}

func TestBindingOfficialGradiiDriverPackages(t *testing.T) {
	expectPackages := func(key string) []string {
		info, ok := binding.Bindings[key]
		require.True(t, ok, "missing binding %s", key)
		pkgs := make([]string, 0, len(info.Drivers))
		for _, d := range info.Drivers {
			pkgs = append(pkgs, d.Package)
		}
		return pkgs
	}

	expectedDB := []string{
		"github.com/gradii/postgres",
		"github.com/gradii/mysql",
		"github.com/gradii/sqlserver",
		"github.com/gradii/sqlite",
	}
	assert.Equal(t, expectedDB, expectPackages(binding.DB))
	assert.Equal(t, expectedDB, expectPackages(binding.Orm))
	assert.Equal(t, []string{"memory", "github.com/gradii/redis"}, expectPackages(binding.Cache))
	assert.Equal(t, []string{"sync", "database", "github.com/gradii/redis"}, expectPackages(binding.Queue))
	assert.Equal(t, []string{"file", "github.com/gradii/redis"}, expectPackages(binding.Session))
	assert.Equal(t, []string{"github.com/gradii/gin", "github.com/gradii/fiber"}, expectPackages(binding.Route))

	// Unforked / third-party packages remain under github.com/goravel/*.
	assert.Equal(t, []string{
		"github.com/goravel/openai",
		"github.com/goravel/anthropic",
		"github.com/goravel/gemini",
	}, expectPackages(binding.AI))
	assert.Equal(t, []string{
		"local",
		"github.com/goravel/s3",
		"github.com/goravel/oss",
		"github.com/goravel/cos",
		"github.com/goravel/minio",
	}, expectPackages(binding.Storage))
}
