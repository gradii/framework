package orm

import (
	"context"
	"database/sql"

	"github.com/gradii/framework/contracts/database/db"
)

type errToSql struct{}

func (errToSql) Count() string                 { return "" }
func (errToSql) Create(_ any) string           { return "" }
func (errToSql) Delete(_ ...any) string        { return "" }
func (errToSql) Find(_ any, _ ...any) string   { return "" }
func (errToSql) First(_ any) string            { return "" }
func (errToSql) ForceDelete(_ ...any) string   { return "" }
func (errToSql) Get(_ any) string              { return "" }
func (errToSql) Pluck(_ string, _ any) string  { return "" }
func (errToSql) Save(_ any) string             { return "" }
func (errToSql) Sum(_ string, _ any) string    { return "" }
func (errToSql) Update(_ any, _ ...any) string { return "" }

type errRow struct {
	err error
}

func (r errRow) Err() error       { return r.err }
func (r errRow) Scan(_ any) error { return r.err }

type errRelationWriter struct {
	err error
}

func (e *errRelationWriter) Save(_ any) error                                        { return e.err }
func (e *errRelationWriter) SaveMany(_ any) error                                    { return e.err }
func (e *errRelationWriter) SaveWithPivot(_ any, _ map[string]any) error             { return e.err }
func (e *errRelationWriter) SaveManyWithPivot(_ any, _ map[any]map[string]any) error { return e.err }
func (e *errRelationWriter) Create(_ any) error                                      { return e.err }
func (e *errRelationWriter) CreateMany(_ any) error                                  { return e.err }
func (e *errRelationWriter) Make(_ map[string]any, _ any) error                      { return e.err }
func (e *errRelationWriter) MakeMany(_ []map[string]any, _ any) error                { return e.err }
func (e *errRelationWriter) FindOrNew(_ any, _ any) error                            { return e.err }
func (e *errRelationWriter) FirstOrNew(_, _ map[string]any, _ any) error             { return e.err }
func (e *errRelationWriter) FirstOrCreate(_, _ map[string]any, _ any) error          { return e.err }
func (e *errRelationWriter) UpdateOrCreate(_, _ map[string]any, _ any) error         { return e.err }
func (e *errRelationWriter) CreateOrFirst(_, _ map[string]any, _ any) error          { return e.err }
func (e *errRelationWriter) Upsert(_ []map[string]any, _ []string, _ ...any) (*db.Result, error) {
	return nil, e.err
}
func (e *errRelationWriter) Associate(_ any) error                          { return e.err }
func (e *errRelationWriter) Dissociate() error                              { return e.err }
func (e *errRelationWriter) Attach(_ []any) error                           { return e.err }
func (e *errRelationWriter) AttachWithPivot(_ map[any]map[string]any) error { return e.err }
func (e *errRelationWriter) Detach(_ ...any) (int64, error)                 { return 0, e.err }
func (e *errRelationWriter) Sync(_ []any) (*db.SyncResult, error)           { return nil, e.err }
func (e *errRelationWriter) SyncWithPivot(_ map[any]map[string]any) (*db.SyncResult, error) {
	return nil, e.err
}
func (e *errRelationWriter) SyncWithPivotValues(_ []any, _ map[string]any) (*db.SyncResult, error) {
	return nil, e.err
}
func (e *errRelationWriter) SyncWithoutDetaching(_ []any) (*db.SyncResult, error) {
	return nil, e.err
}
func (e *errRelationWriter) SyncWithoutDetachingWithPivot(_ map[any]map[string]any) (*db.SyncResult, error) {
	return nil, e.err
}
func (e *errRelationWriter) Toggle(_ []any) (*db.SyncResult, error) { return nil, e.err }
func (e *errRelationWriter) ToggleWithPivot(_ map[any]map[string]any) (*db.SyncResult, error) {
	return nil, e.err
}
func (e *errRelationWriter) UpdateExistingPivot(_ any, _ map[string]any) (int64, error) {
	return 0, e.err
}

type errEngineQuery struct {
	err error
}

func newErrEngineQuery(err error) *errEngineQuery {
	return &errEngineQuery{err: err}
}

func (e *errEngineQuery) BuilderErr() error                         { return e.err }
func (e *errEngineQuery) Clone() EngineQuery                        { return e }
func (e *errEngineQuery) WithContext(_ context.Context) EngineQuery { return e }
func (e *errEngineQuery) Observe(_ any, _ Observer)                 {}
func (e *errEngineQuery) Related(parent any, name string) RelationQuery {
	return &errRelationQuery{errEngineQuery: *e, parent: parent, name: name}
}
func (e *errEngineQuery) Relation(_ any, _ string) RelationWriter {
	return &errRelationWriter{err: e.err}
}
func (e *errEngineQuery) Begin() (EngineQuery, error)                      { return nil, e.err }
func (e *errEngineQuery) BeginTransaction() (EngineQuery, error)           { return nil, e.err }
func (e *errEngineQuery) Commit() error                                    { return e.err }
func (e *errEngineQuery) Context() context.Context                         { return context.Background() }
func (e *errEngineQuery) Count() (int64, error)                            { return 0, e.err }
func (e *errEngineQuery) GetCountForPagination(_ ...string) (int64, error) { return 0, e.err }
func (e *errEngineQuery) Create(_ any) error                               { return e.err }
func (e *errEngineQuery) Chunk(_ uint64, _ any, _ func(int) error) error   { return e.err }
func (e *errEngineQuery) ChunkById(_ uint64, _ any, _ func(int) error, _ ...string) error {
	return e.err
}
func (e *errEngineQuery) ChunkByIdDesc(_ uint64, _ any, _ func(int) error, _ ...string) error {
	return e.err
}
func (e *errEngineQuery) Cursor() chan db.Row {
	ch := make(chan db.Row, 1)
	ch <- errRow{err: e.err}
	close(ch)
	return ch
}
func (e *errEngineQuery) CursorPaginate(_ int, _ string, _ any) (db.CursorPaginator, error) {
	return db.CursorPaginator{}, e.err
}
func (e *errEngineQuery) DB() (*sql.DB, error)                { return nil, e.err }
func (e *errEngineQuery) Delete(_ ...any) (*db.Result, error) { return nil, e.err }
func (e *errEngineQuery) Destroy(_ ...any) (int64, error)     { return 0, e.err }
func (e *errEngineQuery) Distinct(_ ...string) EngineQuery    { return e }
func (e *errEngineQuery) Driver() string                      { return "" }
func (e *errEngineQuery) Each(_ any, _ func(int) error) error { return e.err }
func (e *errEngineQuery) EachById(_ uint64, _ any, _ func(int) error, _ ...string) error {
	return e.err
}
func (e *errEngineQuery) Exec(_ string, _ ...any) (*db.Result, error)          { return nil, e.err }
func (e *errEngineQuery) Exists() (bool, error)                                { return false, e.err }
func (e *errEngineQuery) FillAndInsert(_ any) (*db.Result, error)              { return nil, e.err }
func (e *errEngineQuery) FillAndInsertOrIgnore(_ any) (*db.Result, error)      { return nil, e.err }
func (e *errEngineQuery) FillAndInsertGetId(_ any, _ ...string) (int64, error) { return 0, e.err }
func (e *errEngineQuery) Find(_ any, _ ...any) error                           { return e.err }
func (e *errEngineQuery) FindOr(_ any, _ any, _ func() error) error            { return e.err }
func (e *errEngineQuery) FindOrFail(_ any, _ ...any) error                     { return e.err }
func (e *errEngineQuery) First(_ any) error                                    { return e.err }
func (e *errEngineQuery) FirstOr(_ any, _ func() error) error                  { return e.err }
func (e *errEngineQuery) FirstOrCreate(_ any, _ ...any) error                  { return e.err }
func (e *errEngineQuery) CreateOrFirst(_ any, _ ...any) error                  { return e.err }
func (e *errEngineQuery) IncrementOrCreate(_ any, _ any, _ ...any) error       { return e.err }
func (e *errEngineQuery) FirstOrFail(_ any) error                              { return e.err }
func (e *errEngineQuery) FirstOrNew(_ any, _ any, _ ...any) error              { return e.err }
func (e *errEngineQuery) Fresh(_ any, _ any, _ ...string) error                { return e.err }
func (e *errEngineQuery) Refresh(_ any) error                                  { return e.err }
func (e *errEngineQuery) FindMany(_ any, _ []any, _ ...any) error              { return e.err }
func (e *errEngineQuery) ForceDelete(_ ...any) (*db.Result, error)             { return nil, e.err }
func (e *errEngineQuery) Get(_ any, _ ...any) error                            { return e.err }
func (e *errEngineQuery) Group(_ string) EngineQuery                           { return e }
func (e *errEngineQuery) GroupBy(_ ...string) EngineQuery                      { return e }
func (e *errEngineQuery) Having(_ any, _ ...any) EngineQuery                   { return e }
func (e *errEngineQuery) InRandomOrder() EngineQuery                           { return e }
func (e *errEngineQuery) InTransaction() bool                                  { return false }
func (e *errEngineQuery) Join(_ string, _ ...any) EngineQuery                  { return e }
func (e *errEngineQuery) Lazy(_ any, _ func(int) error, _ ...uint64) error     { return e.err }
func (e *errEngineQuery) LazyById(_ uint64, _ any, _ func(int) error, _ ...string) error {
	return e.err
}
func (e *errEngineQuery) LazyByIdDesc(_ uint64, _ any, _ func(int) error, _ ...string) error {
	return e.err
}
func (e *errEngineQuery) Limit(_ int) EngineQuery                           { return e }
func (e *errEngineQuery) Take(_ int) EngineQuery                            { return e }
func (e *errEngineQuery) Load(_ any, _ string, _ ...any) error              { return e.err }
func (e *errEngineQuery) LoadMissing(_ any, _ string, _ ...any) error       { return e.err }
func (e *errEngineQuery) LoadMorph(_ any, _ string, _ map[string]any) error { return e.err }
func (e *errEngineQuery) LoadMorphCount(_ any, _ string, _ map[string]any) error {
	return e.err
}
func (e *errEngineQuery) LockForUpdate() EngineQuery { return e }
func (e *errEngineQuery) Make(_ any, _ ...any) error { return e.err }
func (e *errEngineQuery) Model(_ any) EngineQuery    { return e }
func (e *errEngineQuery) OfMany(_, _ string, _ ...func(EngineQuery) EngineQuery) EngineQuery {
	return e
}
func (e *errEngineQuery) OfManyColumns(_ []OfManyColumn, _ ...func(EngineQuery) EngineQuery) EngineQuery {
	return e
}
func (e *errEngineQuery) LatestOfMany(_ ...string) EngineQuery            { return e }
func (e *errEngineQuery) OldestOfMany(_ ...string) EngineQuery            { return e }
func (e *errEngineQuery) Offset(_ int) EngineQuery                        { return e }
func (e *errEngineQuery) Omit(_ ...string) EngineQuery                    { return e }
func (e *errEngineQuery) WithZero(_ ...string) EngineQuery                { return e }
func (e *errEngineQuery) Order(_ any) EngineQuery                         { return e }
func (e *errEngineQuery) OrderBy(_ string, _ ...string) EngineQuery       { return e }
func (e *errEngineQuery) OrderByDesc(_ string) EngineQuery                { return e }
func (e *errEngineQuery) OrderByRaw(_ string) EngineQuery                 { return e }
func (e *errEngineQuery) Latest(_ ...string) EngineQuery                  { return e }
func (e *errEngineQuery) Oldest(_ ...string) EngineQuery                  { return e }
func (e *errEngineQuery) OrWhere(_ any, _ ...any) EngineQuery             { return e }
func (e *errEngineQuery) OrWhereBetween(_ string, _, _ any) EngineQuery   { return e }
func (e *errEngineQuery) OrWhereColumn(_ string, _ ...string) EngineQuery { return e }
func (e *errEngineQuery) OrWhereIn(_ any, _ any) EngineQuery              { return e }
func (e *errEngineQuery) OrWhereJsonContains(_ string, _ any) EngineQuery { return e }
func (e *errEngineQuery) OrWhereJsonContainsKey(_ string) EngineQuery     { return e }
func (e *errEngineQuery) OrWhereJsonDoesntContain(_ string, _ any) EngineQuery {
	return e
}
func (e *errEngineQuery) OrWhereJsonDoesntContainKey(_ string) EngineQuery      { return e }
func (e *errEngineQuery) OrWhereJsonLength(_ string, _ ...any) EngineQuery      { return e }
func (e *errEngineQuery) OrWhereNot(_ any, _ ...any) EngineQuery                { return e }
func (e *errEngineQuery) OrWhereNotBetween(_ string, _, _ any) EngineQuery      { return e }
func (e *errEngineQuery) OrWhereNotIn(_ any, _ any) EngineQuery                 { return e }
func (e *errEngineQuery) OrWhereNull(_ string) EngineQuery                      { return e }
func (e *errEngineQuery) Paginate(_, _ int, _ any, _ *int64) error              { return e.err }
func (e *errEngineQuery) SimplePaginate(_, _ int, _ any) (bool, error)          { return false, e.err }
func (e *errEngineQuery) Pluck(_ string, _ any, _ ...string) error              { return e.err }
func (e *errEngineQuery) Sole(_ any) error                                      { return e.err }
func (e *errEngineQuery) Raw(_ string, _ ...any) EngineQuery                    { return e }
func (e *errEngineQuery) Restore(_ ...any) (*db.Result, error)                  { return nil, e.err }
func (e *errEngineQuery) Rollback() error                                       { return e.err }
func (e *errEngineQuery) Save(_ any) error                                      { return e.err }
func (e *errEngineQuery) SaveQuietly(_ any) error                               { return e.err }
func (e *errEngineQuery) Scan(_ any) error                                      { return e.err }
func (e *errEngineQuery) Scopes(_ ...func(EngineQuery) EngineQuery) EngineQuery { return e }
func (e *errEngineQuery) Select(_ ...string) EngineQuery                        { return e }
func (e *errEngineQuery) SelectRaw(_ any, _ ...any) EngineQuery                 { return e }
func (e *errEngineQuery) SelectSub(_ any, _ string) EngineQuery                 { return e }
func (e *errEngineQuery) SharedLock() EngineQuery                               { return e }
func (e *errEngineQuery) Sum(_ string, _ any) error                             { return e.err }
func (e *errEngineQuery) Avg(_ string, _ any) error                             { return e.err }
func (e *errEngineQuery) Min(_ string, _ any) error                             { return e.err }
func (e *errEngineQuery) Max(_ string, _ any) error                             { return e.err }
func (e *errEngineQuery) Increment(_ string, _ ...any) (*db.Result, error)      { return nil, e.err }
func (e *errEngineQuery) Decrement(_ string, _ ...any) (*db.Result, error)      { return nil, e.err }
func (e *errEngineQuery) Touch(_ ...string) (*db.Result, error)                 { return nil, e.err }
func (e *errEngineQuery) Table(_ any, _ ...any) EngineQuery                     { return e }
func (e *errEngineQuery) ToSql() EngineToSql                                    { return errToSql{} }
func (e *errEngineQuery) ToRawSql() EngineToSql                                 { return errToSql{} }
func (e *errEngineQuery) Update(_ any, _ ...any) (*db.Result, error)            { return nil, e.err }
func (e *errEngineQuery) UpdateOrCreate(_ any, _ any, _ any) error              { return e.err }
func (e *errEngineQuery) Upsert(_ any, _ []string, _ ...any) (*db.Result, error) {
	return nil, e.err
}
func (e *errEngineQuery) UsesTimestamps() bool              { return false }
func (e *errEngineQuery) Value(_ string, _ any) error       { return e.err }
func (e *errEngineQuery) ValueOrFail(_ string, _ any) error { return e.err }
func (e *errEngineQuery) UseWritePdo() EngineQuery          { return e }
func (e *errEngineQuery) When(_ bool, _ func(EngineQuery) EngineQuery, _ ...func(EngineQuery) EngineQuery) EngineQuery {
	return e
}
func (e *errEngineQuery) Where(_ any, _ ...any) EngineQuery                  { return e }
func (e *errEngineQuery) WhereRaw(_ string, _ ...any) EngineQuery            { return e }
func (e *errEngineQuery) OrWhereRaw(_ string, _ ...any) EngineQuery          { return e }
func (e *errEngineQuery) WhereAll(_ []string, _ ...any) EngineQuery          { return e }
func (e *errEngineQuery) WhereAny(_ []string, _ ...any) EngineQuery          { return e }
func (e *errEngineQuery) WhereBetween(_ string, _, _ any) EngineQuery        { return e }
func (e *errEngineQuery) WhereColumn(_ string, _ ...string) EngineQuery      { return e }
func (e *errEngineQuery) WhereIn(_ any, _ any) EngineQuery                   { return e }
func (e *errEngineQuery) WhereJsonContains(_ string, _ any) EngineQuery      { return e }
func (e *errEngineQuery) WhereJsonContainsKey(_ string) EngineQuery          { return e }
func (e *errEngineQuery) WhereJsonDoesntContain(_ string, _ any) EngineQuery { return e }
func (e *errEngineQuery) WhereJsonDoesntContainKey(_ string) EngineQuery     { return e }
func (e *errEngineQuery) WhereJsonLength(_ string, _ ...any) EngineQuery     { return e }
func (e *errEngineQuery) WhereNone(_ []string, _ ...any) EngineQuery         { return e }
func (e *errEngineQuery) WhereNot(_ any, _ ...any) EngineQuery               { return e }
func (e *errEngineQuery) WhereNotBetween(_ string, _, _ any) EngineQuery     { return e }
func (e *errEngineQuery) WhereNotIn(_ any, _ any) EngineQuery                { return e }
func (e *errEngineQuery) WhereNotNull(_ string) EngineQuery                  { return e }
func (e *errEngineQuery) WhereNull(_ string) EngineQuery                     { return e }
func (e *errEngineQuery) WhereKey(_ any) EngineQuery                         { return e }
func (e *errEngineQuery) WhereKeyNot(_ any) EngineQuery                      { return e }
func (e *errEngineQuery) Except(_ any) EngineQuery                           { return e }
func (e *errEngineQuery) WithAttributes(_ any, _ ...any) EngineQuery         { return e }
func (e *errEngineQuery) WithoutEvents() EngineQuery                         { return e }
func (e *errEngineQuery) WithoutTouching() EngineQuery                       { return e }
func (e *errEngineQuery) WithoutTouchingOn(_ ...any) EngineQuery             { return e }
func (e *errEngineQuery) ApplyScope(_ string, _ func(EngineQuery) EngineQuery) EngineQuery {
	return e
}
func (e *errEngineQuery) RemoveScope(_ string) EngineQuery                   { return e }
func (e *errEngineQuery) RemoveScopes(_ ...string) EngineQuery               { return e }
func (e *errEngineQuery) RemoveAllScopes() EngineQuery                       { return e }
func (e *errEngineQuery) RemovedScopes() []string                            { return nil }
func (e *errEngineQuery) Without(_ ...string) EngineQuery                    { return e }
func (e *errEngineQuery) WithoutEagerLoads() EngineQuery                     { return e }
func (e *errEngineQuery) AfterQuery(_ func(any) error) EngineQuery           { return e }
func (e *errEngineQuery) WithoutTimestamps(_ func() error) error             { return e.err }
func (e *errEngineQuery) WithTrashed() EngineQuery                           { return e }
func (e *errEngineQuery) WithoutTrashed() EngineQuery                        { return e }
func (e *errEngineQuery) OnlyTrashed() EngineQuery                           { return e }
func (e *errEngineQuery) With(_ ...any) EngineQuery                          { return e }
func (e *errEngineQuery) WithOnly(_ ...any) EngineQuery                      { return e }
func (e *errEngineQuery) Has(_ string, _ ...any) EngineQuery                 { return e }
func (e *errEngineQuery) OrHas(_ string, _ ...any) EngineQuery               { return e }
func (e *errEngineQuery) DoesntHave(_ string, _ ...any) EngineQuery          { return e }
func (e *errEngineQuery) OrDoesntHave(_ string, _ ...any) EngineQuery        { return e }
func (e *errEngineQuery) WhereHas(_ string, _ ...any) EngineQuery            { return e }
func (e *errEngineQuery) OrWhereHas(_ string, _ ...any) EngineQuery          { return e }
func (e *errEngineQuery) WhereDoesntHave(_ string, _ ...any) EngineQuery     { return e }
func (e *errEngineQuery) OrWhereDoesntHave(_ string, _ ...any) EngineQuery   { return e }
func (e *errEngineQuery) HasMorph(_ string, _ []any, _ ...any) EngineQuery   { return e }
func (e *errEngineQuery) OrHasMorph(_ string, _ []any, _ ...any) EngineQuery { return e }
func (e *errEngineQuery) DoesntHaveMorph(_ string, _ []any, _ ...any) EngineQuery {
	return e
}
func (e *errEngineQuery) OrDoesntHaveMorph(_ string, _ []any, _ ...any) EngineQuery {
	return e
}
func (e *errEngineQuery) WhereHasMorph(_ string, _ []any, _ ...any) EngineQuery { return e }
func (e *errEngineQuery) OrWhereHasMorph(_ string, _ []any, _ ...any) EngineQuery {
	return e
}
func (e *errEngineQuery) WhereDoesntHaveMorph(_ string, _ []any, _ ...any) EngineQuery {
	return e
}
func (e *errEngineQuery) OrWhereDoesntHaveMorph(_ string, _ []any, _ ...any) EngineQuery {
	return e
}
func (e *errEngineQuery) WithAggregate(_ string, _ any, _ string, _ ...any) EngineQuery {
	return e
}
func (e *errEngineQuery) WithCount(_ ...any) EngineQuery                        { return e }
func (e *errEngineQuery) WithMax(_ string, _ any, _ ...any) EngineQuery         { return e }
func (e *errEngineQuery) WithMin(_ string, _ any, _ ...any) EngineQuery         { return e }
func (e *errEngineQuery) WithSum(_ string, _ any, _ ...any) EngineQuery         { return e }
func (e *errEngineQuery) WithAvg(_ string, _ any, _ ...any) EngineQuery         { return e }
func (e *errEngineQuery) WithExists(_ ...string) EngineQuery                    { return e }
func (e *errEngineQuery) WhereRelation(_ string, _ any, _ ...any) EngineQuery   { return e }
func (e *errEngineQuery) OrWhereRelation(_ string, _ any, _ ...any) EngineQuery { return e }
func (e *errEngineQuery) WhereDoesntHaveRelation(_ string, _ any, _ ...any) EngineQuery {
	return e
}
func (e *errEngineQuery) OrWhereDoesntHaveRelation(_ string, _ any, _ ...any) EngineQuery {
	return e
}
func (e *errEngineQuery) WithWhereHas(_ string, _ ...any) EngineQuery      { return e }
func (e *errEngineQuery) WhereBelongsTo(_ any, _ ...string) EngineQuery    { return e }
func (e *errEngineQuery) OrWhereBelongsTo(_ any, _ ...string) EngineQuery  { return e }
func (e *errEngineQuery) WhereAttachedTo(_ any, _ ...string) EngineQuery   { return e }
func (e *errEngineQuery) OrWhereAttachedTo(_ any, _ ...string) EngineQuery { return e }
func (e *errEngineQuery) WhereAttachedToCollection(_ any, _ ...string) EngineQuery {
	return e
}
func (e *errEngineQuery) WhereMorphedTo(_ string, _ any) EngineQuery      { return e }
func (e *errEngineQuery) OrWhereMorphedTo(_ string, _ any) EngineQuery    { return e }
func (e *errEngineQuery) WhereNotMorphedTo(_ string, _ any) EngineQuery   { return e }
func (e *errEngineQuery) OrWhereNotMorphedTo(_ string, _ any) EngineQuery { return e }

type errRelationQuery struct {
	errEngineQuery
	parent any
	name   string
}

func newErrRelationQuery(err error, parent any, name string) *errRelationQuery {
	return &errRelationQuery{errEngineQuery: errEngineQuery{err: err}, parent: parent, name: name}
}

func (e *errRelationQuery) GetResults(_ any) error                         { return e.err }
func (e *errRelationQuery) Is(_ any) bool                                  { return false }
func (e *errRelationQuery) IsNot(_ any) bool                               { return true }
func (e *errRelationQuery) RawUpdate(_ map[string]any) (*db.Result, error) { return nil, e.err }
func (e *errRelationQuery) Touch(_ ...string) (*db.Result, error)          { return nil, e.err }
func (e *errRelationQuery) GetParent() any                                 { return e.parent }
func (e *errRelationQuery) GetRelated() any                                { return nil }
func (e *errRelationQuery) GetQualifiedParentKeyName() string              { return "" }
func (e *errRelationQuery) CreatedAt() string                              { return "created_at" }
func (e *errRelationQuery) UpdatedAt() string                              { return "updated_at" }
func (e *errRelationQuery) WithBuilder(_ EngineQuery) RelationQuery        { return e }

var (
	_ db.Row         = errRow{}
	_ RelationWriter = (*errRelationWriter)(nil)
	_ EngineQuery    = (*errEngineQuery)(nil)
	_ RelationQuery  = (*errRelationQuery)(nil)
)
