package gorm

import (
	"database/sql/driver"
	"fmt"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/mysql"
	"github.com/gradii/postgres"
	"github.com/gradii/sqlite"
	"github.com/gradii/sqlserver"
)

// drelDialectSpec bundles a real external driver dialect with its identifier quote function and
// positional placeholder renderer so tests can verify exact compiled SQL and recorded driver args
// across MySQL, PostgreSQL, SQLite, and SQL Server.
type drelDialectSpec struct {
	name    string
	dialect func() contractsdriver.Dialect
	quote   func(string) string
	ph      func(int) string
}

func drelAllDialects() []drelDialectSpec {
	return []drelDialectSpec{
		{
			name:    mysql.Name,
			dialect: func() contractsdriver.Dialect { return mysql.NewDialect() },
			quote:   func(s string) string { return "`" + s + "`" },
			ph:      func(int) string { return "?" },
		},
		{
			name:    postgres.Name,
			dialect: func() contractsdriver.Dialect { return postgres.NewDialect() },
			quote:   func(s string) string { return `"` + s + `"` },
			ph:      func(n int) string { return fmt.Sprintf("$%d", n) },
		},
		{
			name:    sqlite.Name,
			dialect: func() contractsdriver.Dialect { return sqlite.NewDialect() },
			quote:   func(s string) string { return `"` + s + `"` },
			ph:      func(int) string { return "?" },
		},
		{
			name:    sqlserver.Name,
			dialect: func() contractsdriver.Dialect { return sqlserver.NewDialect() },
			quote:   func(s string) string { return "[" + s + "]" },
			ph:      func(n int) string { return fmt.Sprintf("@p%d", n) },
		},
	}
}

func (d drelDialectSpec) col(table, column string) string {
	if column == "*" {
		return d.quote(table) + ".*"
	}
	return d.quote(table) + "." + d.quote(column)
}

var drelReservedAliasPattern = regexp.MustCompile(`\blaravel_reserved_\d+\b`)

func drelUseCleanMorphMap(t *testing.T) {
	t.Helper()
	morphmap.Reset()
	morphmap.RequireMorphMap(false)
	t.Cleanup(func() {
		morphmap.Reset()
		morphmap.RequireMorphMap(false)
	})
}

func drelRecordedLast(t *testing.T, recorder *dialectRecorder) recordedStatement {
	t.Helper()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	require.NotEmpty(t, recorder.stmts, "expected at least one recorded SQL statement")
	return recorder.stmts[len(recorder.stmts)-1]
}

func drelRecordedAll(t *testing.T, recorder *dialectRecorder) []recordedStatement {
	t.Helper()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	require.NotEmpty(t, recorder.stmts, "expected recorded SQL statements")
	out := make([]recordedStatement, len(recorder.stmts))
	copy(out, recorder.stmts)
	return out
}

// --- Models for WhereHas / WithCount / Aggregates ----------------------------

type drelTag struct {
	ID     uint   `gorm:"column:id;primaryKey"`
	PostID uint   `gorm:"column:post_id"`
	Label  string `gorm:"column:label"`
}

func (drelTag) TableName() string { return "tags" }

type drelComment struct {
	ID       uint   `gorm:"column:id;primaryKey"`
	PostID   uint   `gorm:"column:post_id"`
	Body     string `gorm:"column:body"`
	Approved bool   `gorm:"column:approved"`
	Spam     bool   `gorm:"column:spam"`
}

func (drelComment) TableName() string { return "comments" }

type drelPost struct {
	ID        uint           `gorm:"column:id;primaryKey"`
	UserID    uint           `gorm:"column:user_id"`
	Title     string         `gorm:"column:title"`
	Category  string         `gorm:"column:category"`
	Published bool           `gorm:"column:published"`
	Flagged   bool           `gorm:"column:flagged"`
	Views     int            `gorm:"column:views"`
	Score     int            `gorm:"column:score"`
	Comments  []*drelComment `gorm:"-"`
	Tags      []*drelTag     `gorm:"-"`
}

func (drelPost) TableName() string { return "posts" }

func (drelPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.HasMany{Related: &drelComment{}, ForeignKey: "post_id", LocalKey: "id"},
		"Tags":     contractsorm.HasMany{Related: &drelTag{}, ForeignKey: "post_id", LocalKey: "id"},
	}
}

type drelUser struct {
	ID             uint        `gorm:"column:id;primaryKey"`
	Name           string      `gorm:"column:name"`
	Status         string      `gorm:"column:status"`
	Role           string      `gorm:"column:role"`
	Region         string      `gorm:"column:region"`
	Tier           int         `gorm:"column:tier"`
	Posts          []*drelPost `gorm:"-"`
	PublishedPosts []*drelPost `gorm:"-"`
}

func (drelUser) TableName() string { return "users" }

func (drelUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &drelPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"PublishedPosts": contractsorm.HasMany{
			Related:    &drelPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Where("published", true)
			},
		},
	}
}

// --- Self-referencing model --------------------------------------------------

type drelSelfNode struct {
	ID         uint            `gorm:"column:id;primaryKey"`
	ParentID   uint            `gorm:"column:parent_id"`
	Label      string          `gorm:"column:label"`
	ParentNode *drelSelfNode   `gorm:"-"`
	ChildNode  *drelSelfNode   `gorm:"-"`
	ChildNodes []*drelSelfNode `gorm:"-"`
}

func (drelSelfNode) TableName() string { return "nodes" }

func (drelSelfNode) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"ParentNode": contractsorm.BelongsTo{Related: &drelSelfNode{}, ForeignKey: "parent_id", OwnerKey: "id"},
		"ChildNode":  contractsorm.HasOne{Related: &drelSelfNode{}, ForeignKey: "parent_id", LocalKey: "id"},
		"ChildNodes": contractsorm.HasMany{Related: &drelSelfNode{}, ForeignKey: "parent_id", LocalKey: "id"},
	}
}

// --- SoftDeletes + ApplyScope models (including HasManyThrough) --------------

type drelSoftPost struct {
	databaseorm.SoftDeletes

	ID        uint   `gorm:"column:id;primaryKey"`
	UserID    uint   `gorm:"column:user_id"`
	Title     string `gorm:"column:title"`
	Published bool   `gorm:"column:published"`
	Featured  bool   `gorm:"column:featured"`
	Views     int    `gorm:"column:views"`
}

func (drelSoftPost) TableName() string { return "soft_posts" }

type drelSoftUser struct {
	databaseorm.SoftDeletes

	ID        uint            `gorm:"column:id;primaryKey"`
	CountryID uint            `gorm:"column:country_id"`
	Active    bool            `gorm:"column:active"`
	Posts     []*drelSoftPost `gorm:"-"`
}

func (drelSoftUser) TableName() string { return "soft_users" }

func (drelSoftUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &drelSoftPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("on_query_published", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sq.Where("published", true)
				})
			},
		},
	}
}

type drelSoftCountry struct {
	databaseorm.SoftDeletes

	ID    uint            `gorm:"column:id;primaryKey"`
	Code  string          `gorm:"column:code"`
	Tier  int             `gorm:"column:tier"`
	Posts []*drelSoftPost `gorm:"-"`
}

func (drelSoftCountry) TableName() string { return "soft_countries" }

func (drelSoftCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasManyThrough{
			Related:        &drelSoftPost{},
			Through:        &drelSoftUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("on_query_published", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sq.Where("soft_posts.published", true)
				})
			},
		},
	}
}

// --- Heterogeneous custom-PK polymorphic models ------------------------------

type drelMorphPost struct {
	databaseorm.SoftDeletes

	PostID uint   `gorm:"column:post_id;primaryKey"`
	Title  string `gorm:"column:title"`
}

func (drelMorphPost) TableName() string { return "morph_posts" }

type drelMorphVideo struct {
	VideoID uint   `gorm:"column:video_id;primaryKey"`
	Title   string `gorm:"column:title"`
}

func (drelMorphVideo) TableName() string { return "morph_videos" }

type drelMorphComment struct {
	ID              uint   `gorm:"column:id;primaryKey"`
	Body            string `gorm:"column:body"`
	CommentableType string `gorm:"column:commentable_type"`
	CommentableID   uint   `gorm:"column:commentable_id"`
	Commentable     any    `gorm:"-"`
}

func (drelMorphComment) TableName() string { return "morph_comments" }

func (drelMorphComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:       "commentable",
			TypeColumn: "commentable_type",
			IDColumn:   "commentable_id",
		},
	}
}

// =============================================================================
// 1. WhereHas / OrWhereHas / WhereDoesntHave / OrWhereDoesntHave
// =============================================================================

func TestDialectRelationsSQL_WhereHasFamilyWithJoinHavingAndCount(t *testing.T) {
	for _, d := range drelAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote

			t.Run("WhereHas with closure Join Where GroupBy Having and outer Where before and after", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				built := query.
					Where("status", "active").
					WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.
							Join("comments", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
								return j.WhereColumn("comments.post_id", "posts.id").
									Where("comments.approved", true)
							}).
							Where(func(w contractsorm.EngineQuery) contractsorm.EngineQuery {
								return w.Where("posts.category", "tech").OrWhere("posts.category", "go")
							}).
							GroupBy("posts.id").
							Having("posts.views", ">", 50)
					}).
					Where("role", "editor")

				wantSQL := fmt.Sprintf(
					"select * from %s where %s = %s and exists (select * from %s inner join %s on %s = %s and %s = %s where %s = %s and (%s = %s or %s = %s) group by %s having %s > %s) and %s = %s",
					q("users"),
					q("status"), d.ph(1),
					q("posts"),
					q("comments"), d.col("comments", "post_id"), d.col("posts", "id"), d.col("comments", "approved"), d.ph(2),
					d.col("users", "id"), d.col("posts", "user_id"),
					d.col("posts", "category"), d.ph(3), d.col("posts", "category"), d.ph(4),
					d.col("posts", "id"),
					d.col("posts", "views"), d.ph(5),
					q("role"), d.ph(6),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelUser{}))

				var dest []drelUser
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{"active", true, "tech", "go", int64(50), "editor"}, stmt.args)
			})

			t.Run("OrWhereHas WhereDoesntHave and OrWhereDoesntHave chain with Join and Having", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				built := query.
					Where("status", "draft").
					OrWhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("published", true)
					}).
					WhereDoesntHave("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("flagged", true)
					}).
					OrWhereDoesntHave("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.
							Join("comments", func(j contractsorm.EngineQuery) contractsorm.EngineQuery {
								return j.WhereColumn("comments.post_id", "posts.id").
									Where("comments.spam", true)
							}).
							Where("posts.views", "<", 10).
							Having("posts.score", "<=", 0)
					}).
					Where("region", "eu")

				wantSQL := fmt.Sprintf(
					"select * from %s where %s = %s or exists (select * from %s where %s = %s and %s = %s) and not exists (select * from %s where %s = %s and %s = %s) or not exists (select * from %s inner join %s on %s = %s and %s = %s where %s = %s and %s < %s having %s <= %s) and %s = %s",
					q("users"),
					q("status"), d.ph(1),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("published"), d.ph(2),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("flagged"), d.ph(3),
					q("posts"), q("comments"), d.col("comments", "post_id"), d.col("posts", "id"), d.col("comments", "spam"), d.ph(4),
					d.col("users", "id"), d.col("posts", "user_id"), d.col("posts", "views"), d.ph(5), d.col("posts", "score"), d.ph(6),
					q("region"), d.ph(7),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelUser{}))

				var dest []drelUser
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{"draft", true, true, true, int64(10), int64(0), "eu"}, stmt.args)
			})

			t.Run("Count operator WhereHas >= 2 inlines numeric count and preserves placeholder numbering", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				built := query.
					Where("status", "active").
					WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("published", true).Having("views", ">", 10)
					}, ">=", 2).
					Where("role", "author")

				wantSQL := fmt.Sprintf(
					"select * from %s where %s = %s and (select count(*) from %s where %s = %s and %s = %s having %s > %s) >= 2 and %s = %s",
					q("users"),
					q("status"), d.ph(1),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("published"), d.ph(2), q("views"), d.ph(3),
					q("role"), d.ph(4),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelUser{}))

				var dest []drelUser
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{"active", true, int64(10), "author"}, stmt.args)
			})
		})
	}
}

func TestDialectRelationsSQL_NestedDottedVsClosureEquivalence(t *testing.T) {
	for _, d := range drelAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote

			t.Run("Has(Posts.Comments) equals WhereHas(Posts, Has(Comments))", func(t *testing.T) {
				qDot, recDot := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				qClosure, recClosure := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})

				dotBuilt := qDot.Has("Posts.Comments")
				closureBuilt := qClosure.WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
					return rel.Has("Comments")
				})

				wantSQL := fmt.Sprintf(
					"select * from %s where exists (select * from %s where %s = %s and exists (select * from %s where %s = %s))",
					q("users"),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"),
					q("comments"), d.col("posts", "id"), d.col("comments", "post_id"),
				)

				assert.Equal(t, wantSQL, dotBuilt.ToSql().Get(&[]drelUser{}))
				assert.Equal(t, dotBuilt.ToSql().Get(&[]drelUser{}), closureBuilt.ToSql().Get(&[]drelUser{}))

				var u1, u2 []drelUser
				require.NoError(t, dotBuilt.Get(&u1))
				require.NoError(t, closureBuilt.Get(&u2))
				assert.Equal(t, wantSQL, drelRecordedLast(t, recDot).sql)
				assert.Equal(t, drelRecordedLast(t, recDot).sql, drelRecordedLast(t, recClosure).sql)
				assert.Empty(t, drelRecordedLast(t, recDot).args)
			})

			t.Run("WhereHas(Posts.Comments, cb, >=, 2) equals nested closure WhereHas and DoesntHave(Posts.Comments)", func(t *testing.T) {
				qDot, recDot := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				qClosure, recClosure := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})

				dotBuilt := qDot.Where("status", "active").
					WhereHas("Posts.Comments", func(c contractsorm.EngineQuery) contractsorm.EngineQuery {
						return c.Where("approved", true)
					}, ">=", 2).
					OrHas("Posts.Tags")

				closureBuilt := qClosure.Where("status", "active").
					WhereHas("Posts", func(p contractsorm.EngineQuery) contractsorm.EngineQuery {
						return p.WhereHas("Comments", func(c contractsorm.EngineQuery) contractsorm.EngineQuery {
							return c.Where("approved", true)
						}, ">=", 2)
					}).
					OrWhereHas("Posts", func(p contractsorm.EngineQuery) contractsorm.EngineQuery {
						return p.Has("Tags")
					})

				wantSQL := fmt.Sprintf(
					"select * from %s where %s = %s and exists (select * from %s where %s = %s and (select count(*) from %s where %s = %s and %s = %s) >= 2) or exists (select * from %s where %s = %s and exists (select * from %s where %s = %s))",
					q("users"),
					q("status"), d.ph(1),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"),
					q("comments"), d.col("posts", "id"), d.col("comments", "post_id"), q("approved"), d.ph(2),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"),
					q("tags"), d.col("posts", "id"), d.col("tags", "post_id"),
				)

				var u1, u2 []drelUser
				require.NoError(t, dotBuilt.Get(&u1))
				require.NoError(t, closureBuilt.Get(&u2))
				assert.Equal(t, wantSQL, drelRecordedLast(t, recDot).sql)
				assert.Equal(t, drelRecordedLast(t, recDot).sql, drelRecordedLast(t, recClosure).sql)
				assert.Equal(t, []driver.Value{"active", true}, drelRecordedLast(t, recDot).args)
				assert.Equal(t, drelRecordedLast(t, recDot).args, drelRecordedLast(t, recClosure).args)

				qDoesnt := newDialectQuery(t, d.dialect(), d.name, nil, &drelUser{}).DoesntHave("Posts.Comments")
				wantDoesnt := fmt.Sprintf(
					"select * from %s where not exists (select * from %s where %s = %s and exists (select * from %s where %s = %s))",
					q("users"),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"),
					q("comments"), d.col("posts", "id"), d.col("comments", "post_id"),
				)
				assert.Equal(t, wantDoesnt, qDoesnt.ToSql().Get(&[]drelUser{}))
			})
		})
	}
}

func TestDialectRelationsSQL_SelfReferencingAliasQuoting(t *testing.T) {
	for _, d := range drelAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote

			t.Run("WhereHas on self-referencing HasMany quotes laravel_reserved_N in dialect delimiters", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelSelfNode{})
				built := query.
					Where("label", "root").
					WhereHas("ChildNodes", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("label", "leaf")
					})

				var dest []drelSelfNode
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)

				alias := drelReservedAliasPattern.FindString(stmt.sql)
				require.NotEmpty(t, alias, "expected laravel_reserved_N alias in %s", stmt.sql)

				wantSQL := fmt.Sprintf(
					"select * from %s where %s = %s and exists (select * from %s as %s where %s = %s and %s = %s)",
					q("nodes"),
					q("label"), d.ph(1),
					q("nodes"), q(alias),
					d.col("nodes", "id"), d.col(alias, "parent_id"),
					q("label"), d.ph(2),
				)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{"root", "leaf"}, stmt.args)
			})

			t.Run("Nested self Has(ParentNode.ChildNode) equals WhereHas(ParentNode, Has(ChildNode))", func(t *testing.T) {
				dotQuery := newDialectQuery(t, d.dialect(), d.name, nil, &drelSelfNode{}).Has("ParentNode.ChildNode")
				closureQuery := newDialectQuery(t, d.dialect(), d.name, nil, &drelSelfNode{}).
					WhereHas("ParentNode", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Has("ChildNode")
					})

				dotSQL := dotQuery.ToSql().Get(&[]drelSelfNode{})
				closureSQL := closureQuery.ToSql().Get(&[]drelSelfNode{})

				dotAlias := drelReservedAliasPattern.FindString(dotSQL)
				closureAlias := drelReservedAliasPattern.FindString(closureSQL)
				require.NotEmpty(t, dotAlias)
				require.NotEmpty(t, closureAlias)

				wantNormalized := fmt.Sprintf(
					"select * from %s where exists (select * from %s as %s where %s = %s and exists (select * from %s where %s = %s))",
					q("nodes"),
					q("nodes"), q("laravel_reserved_N"),
					d.col("laravel_reserved_N", "id"), d.col("nodes", "parent_id"),
					q("nodes"),
					d.col("laravel_reserved_N", "id"), d.col("nodes", "parent_id"),
				)
				assert.Equal(t, wantNormalized, drelReservedAliasPattern.ReplaceAllString(dotSQL, "laravel_reserved_N"))
				assert.Equal(t, wantNormalized, drelReservedAliasPattern.ReplaceAllString(closureSQL, "laravel_reserved_N"))
			})
		})
	}
}

func TestDialectRelationsSQL_SoftDeletesAndBuilderApplyScopes(t *testing.T) {
	for _, d := range drelAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote

			t.Run("Direct HasMany where parent and related carry SoftDeletes and builder ApplyScope", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelSoftUser{})
				built := query.
					ApplyScope("outer_active", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.Where("active", true)
					}).
					Where("country_id", 7).
					WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.
							Where("views", ">", 100).
							ApplyScope("cb_featured", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
								return s.Where("featured", true)
							})
					})

				wantSQL := fmt.Sprintf(
					"select * from %s where %s = %s and exists (select * from %s where %s = %s and %s > %s and %s is null and %s = %s and %s = %s) and %s is null and %s = %s",
					q("soft_users"),
					q("country_id"), d.ph(1),
					q("soft_posts"),
					d.col("soft_users", "id"), d.col("soft_posts", "user_id"),
					q("views"), d.ph(2),
					d.col("soft_posts", "deleted_at"),
					q("published"), d.ph(3),
					q("featured"), d.ph(4),
					d.col("soft_users", "deleted_at"),
					q("active"), d.ph(5),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelSoftUser{}))

				var dest []drelSoftUser
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{int64(7), int64(100), true, true, true}, stmt.args)
			})

			t.Run("HasManyThrough where parent through and related carry SoftDeletes and ApplyScope", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelSoftCountry{})
				built := query.
					ApplyScope("outer_tier", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.Where("soft_countries.tier", 1)
					}).
					Where("soft_countries.code", "DE").
					WhereHas("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.
							Where("soft_posts.views", ">", 250).
							ApplyScope("cb_featured", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
								return s.Where("soft_posts.featured", true)
							})
					})

				wantSQL := fmt.Sprintf(
					"select * from %s where %s = %s and exists (select * from %s inner join %s on %s = %s where %s = %s and %s > %s and %s is null and %s = %s and %s = %s and %s is null) and %s is null and %s = %s",
					q("soft_countries"),
					d.col("soft_countries", "code"), d.ph(1),
					q("soft_posts"),
					q("soft_users"), d.col("soft_users", "id"), d.col("soft_posts", "user_id"),
					d.col("soft_countries", "id"), d.col("soft_users", "country_id"),
					d.col("soft_posts", "views"), d.ph(2),
					d.col("soft_posts", "deleted_at"),
					d.col("soft_posts", "published"), d.ph(3),
					d.col("soft_posts", "featured"), d.ph(4),
					d.col("soft_users", "deleted_at"),
					d.col("soft_countries", "deleted_at"),
					d.col("soft_countries", "tier"), d.ph(5),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelSoftCountry{}))

				var dest []drelSoftCountry
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{"DE", int64(250), true, true, int64(1)}, stmt.args)
			})
		})
	}
}

// =============================================================================
// 2. WhereHasMorph / WhereDoesntHaveMorph & WhereMorphedTo / WhereNotMorphedTo
// =============================================================================

func TestDialectRelationsSQL_MorphExistenceAndMorphedToNullSafe(t *testing.T) {
	for _, d := range drelAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote

			nullSafeExpr := func(colExpr, paramExpr string) string {
				switch d.name {
				case mysql.Name:
					return colExpr + " <=> " + paramExpr
				case sqlite.Name:
					return colExpr + " is " + paramExpr
				case sqlserver.Name:
					return "exists (select " + colExpr + " intersect select " + paramExpr + ")"
				default:
					return colExpr + " is not distinct from " + paramExpr
				}
			}

			t.Run("WhereHasMorph across heterogeneous custom-PK models with per-type callback", func(t *testing.T) {
				drelUseCleanMorphMap(t)

				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelMorphComment{})
				built := query.
					Where("body", "hello").
					WhereHasMorph("Commentable", []any{&drelMorphPost{}, &drelMorphVideo{}}, func(sub contractsorm.EngineQuery, morphType string) contractsorm.EngineQuery {
						if morphType == "morph_posts" {
							return sub.Where("title", "go-guide")
						}
						return sub.Where("title", "go-talk")
					}).
					Where("id", ">", 5)

				wantSQL := fmt.Sprintf(
					"select * from %s where %s = %s and ((%s = %s and exists (select * from %s where %s = %s and %s = %s and %s is null)) or (%s = %s and exists (select * from %s where %s = %s and %s = %s))) and %s > %s",
					q("morph_comments"),
					q("body"), d.ph(1),
					d.col("morph_comments", "commentable_type"), d.ph(2),
					q("morph_posts"), d.col("morph_comments", "commentable_id"), d.col("morph_posts", "post_id"), q("title"), d.ph(3), d.col("morph_posts", "deleted_at"),
					d.col("morph_comments", "commentable_type"), d.ph(4),
					q("morph_videos"), d.col("morph_comments", "commentable_id"), d.col("morph_videos", "video_id"), q("title"), d.ph(5),
					q("id"), d.ph(6),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelMorphComment{}))

				var dest []drelMorphComment
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{"hello", "morph_posts", "go-guide", "morph_videos", "go-talk", int64(5)}, stmt.args)
			})

			t.Run("WhereDoesntHaveMorph explicit types and wildcard auto-discovery with null-morph branch", func(t *testing.T) {
				drelUseCleanMorphMap(t)
				morphmap.Register(map[string]any{
					"post":  &drelMorphPost{},
					"video": &drelMorphVideo{},
				})

				// Explicit heterogeneous list.
				qExplicit, recExplicit := newRecordingDialectQuery(t, d.dialect(), d.name, &drelMorphComment{})
				builtExplicit := qExplicit.WhereDoesntHaveMorph("Commentable", []any{&drelMorphPost{}, &drelMorphVideo{}}, func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Where("title", "pinned")
				})

				wantExplicit := fmt.Sprintf(
					"select * from %s where ((%s = %s and not exists (select * from %s where %s = %s and %s = %s and %s is null)) or (%s = %s and not exists (select * from %s where %s = %s and %s = %s)))",
					q("morph_comments"),
					d.col("morph_comments", "commentable_type"), d.ph(1),
					q("morph_posts"), d.col("morph_comments", "commentable_id"), d.col("morph_posts", "post_id"), q("title"), d.ph(2), d.col("morph_posts", "deleted_at"),
					d.col("morph_comments", "commentable_type"), d.ph(3),
					q("morph_videos"), d.col("morph_comments", "commentable_id"), d.col("morph_videos", "video_id"), q("title"), d.ph(4),
				)

				var explicitDest []drelMorphComment
				require.NoError(t, builtExplicit.Get(&explicitDest))
				stmtExplicit := drelRecordedLast(t, recExplicit)
				assert.Equal(t, wantExplicit, stmtExplicit.sql)
				assert.Equal(t, []driver.Value{"post", "pinned", "video", "pinned"}, stmtExplicit.args)

				// Wildcard "*" auto-discovery reads distinct commentable_type first and appends `or commentable_type is null`.
				qWild, recWild := newRecordingDialectQuery(t, d.dialect(), d.name, &drelMorphComment{})
				wantDistinctSQL := fmt.Sprintf("select distinct %s from %s", q("commentable_type"), q("morph_comments"))
				if d.name == postgres.Name {
					wantDistinctSQL = fmt.Sprintf("select distinct on (%s) %s from %s", q("commentable_type"), q("commentable_type"), q("morph_comments"))
				}
				recWild.returnRows(wantDistinctSQL, []string{"commentable_type"},
					[]driver.Value{"post"},
					[]driver.Value{"video"},
				)

				var wildDest []drelMorphComment
				require.NoError(t, qWild.Where("body", "check").WhereDoesntHaveMorph("Commentable", []any{"*"}).Get(&wildDest))
				stmts := drelRecordedAll(t, recWild)
				require.Len(t, stmts, 2)
				assert.Equal(t, wantDistinctSQL, stmts[0].sql)

				wantWild := fmt.Sprintf(
					"select * from %s where %s = %s and ((%s = %s and not exists (select * from %s where %s = %s and %s is null)) or (%s = %s and not exists (select * from %s where %s = %s)) or %s is null)",
					q("morph_comments"),
					q("body"), d.ph(1),
					d.col("morph_comments", "commentable_type"), d.ph(2),
					q("morph_posts"), d.col("morph_comments", "commentable_id"), d.col("morph_posts", "post_id"), d.col("morph_posts", "deleted_at"),
					d.col("morph_comments", "commentable_type"), d.ph(3),
					q("morph_videos"), d.col("morph_comments", "commentable_id"), d.col("morph_videos", "video_id"),
					d.col("morph_comments", "commentable_type"),
				)
				assert.Equal(t, wantWild, stmts[1].sql)
				assert.Equal(t, []driver.Value{"check", "post", "video"}, stmts[1].args)
			})

			t.Run("WhereMorphedTo and OrWhereMorphedTo with heterogeneous custom-PK models", func(t *testing.T) {
				drelUseCleanMorphMap(t)

				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelMorphComment{})
				targets := []any{
					&drelMorphPost{PostID: 11},
					&drelMorphVideo{VideoID: 22},
					&drelMorphPost{PostID: 33},
				}
				built := query.
					WhereMorphedTo("Commentable", &drelMorphPost{PostID: 7}).
					OrWhereMorphedTo("Commentable", targets)

				wantSQL := fmt.Sprintf(
					"select * from %s where ((%s = %s and %s in (%s))) or ((%s = %s and %s in (%s, %s)) or (%s = %s and %s in (%s)))",
					q("morph_comments"),
					d.col("morph_comments", "commentable_type"), d.ph(1),
					d.col("morph_comments", "commentable_id"), d.ph(2),
					d.col("morph_comments", "commentable_type"), d.ph(3),
					d.col("morph_comments", "commentable_id"), d.ph(4), d.ph(5),
					d.col("morph_comments", "commentable_type"), d.ph(6),
					d.col("morph_comments", "commentable_id"), d.ph(7),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelMorphComment{}))

				var dest []drelMorphComment
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{
					"morph_posts", int64(7),
					"morph_posts", int64(11), int64(33),
					"morph_videos", int64(22),
				}, stmt.args)
			})

			t.Run("WhereNotMorphedTo single custom-PK model heterogeneous slice and class string pin dialect null-safe SQL", func(t *testing.T) {
				drelUseCleanMorphMap(t)
				typeCol := d.col("morph_comments", "commentable_type")
				idCol := d.col("morph_comments", "commentable_id")

				// Single model (@p1, @p2 on SQL Server; $1, $2 on Postgres).
				qSingle, recSingle := newRecordingDialectQuery(t, d.dialect(), d.name, &drelMorphComment{})
				builtSingle := qSingle.WhereNotMorphedTo("Commentable", &drelMorphPost{PostID: 42})
				wantSingle := fmt.Sprintf(
					"select * from %s where not ((%s and %s in (%s)))",
					q("morph_comments"),
					nullSafeExpr(typeCol, d.ph(1)),
					idCol, d.ph(2),
				)
				assert.Equal(t, wantSingle, builtSingle.ToSql().Get(&[]drelMorphComment{}))

				var singleDest []drelMorphComment
				require.NoError(t, builtSingle.Get(&singleDest))
				stmtSingle := drelRecordedLast(t, recSingle)
				assert.Equal(t, wantSingle, stmtSingle.sql)
				assert.Equal(t, []driver.Value{"morph_posts", int64(42)}, stmtSingle.args)

				// Heterogeneous custom-PK collection + OrWhereNotMorphedTo class string.
				qHetero, recHetero := newRecordingDialectQuery(t, d.dialect(), d.name, &drelMorphComment{})
				builtHetero := qHetero.
					Where("body", "keep").
					WhereNotMorphedTo("Commentable", []any{
						&drelMorphPost{PostID: 101},
						&drelMorphVideo{VideoID: 202},
						&drelMorphPost{PostID: 303},
					}).
					OrWhereNotMorphedTo("Commentable", "legacy_type")

				wantHetero := fmt.Sprintf(
					"select * from %s where %s = %s and not ((%s and %s in (%s, %s)) or (%s and %s in (%s))) or not (%s)",
					q("morph_comments"),
					q("body"), d.ph(1),
					nullSafeExpr(typeCol, d.ph(2)), idCol, d.ph(3), d.ph(4),
					nullSafeExpr(typeCol, d.ph(5)), idCol, d.ph(6),
					nullSafeExpr(typeCol, d.ph(7)),
				)
				assert.Equal(t, wantHetero, builtHetero.ToSql().Get(&[]drelMorphComment{}))

				var heteroDest []drelMorphComment
				require.NoError(t, builtHetero.Get(&heteroDest))
				stmtHetero := drelRecordedLast(t, recHetero)
				assert.Equal(t, wantHetero, stmtHetero.sql)
				assert.Equal(t, []driver.Value{
					"keep",
					"morph_posts", int64(101), int64(303),
					"morph_videos", int64(202),
					"legacy_type",
				}, stmtHetero.args)
			})
		})
	}
}

// =============================================================================
// 3. WithCount / WithSum / WithAvg / WithMin / WithMax / WithExists
// =============================================================================

func TestDialectRelationsSQL_WithAggregatesSelectSubAndWithExists(t *testing.T) {
	for _, d := range drelAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote

			t.Run("Select(id) + scoped WithCount + outer Where + outer Having orders select-where-having bindings", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				// Call Where BEFORE Select and WithCount to prove select bindings still bind as $1 / @p1
				// ahead of where ($2 / @p2) and having ($3 / @p3).
				built := query.
					Where("status", "active").
					Select("id").
					WithCount(contractsorm.RelationCount{
						Name: "Posts",
						Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
							return rel.Where("views", ">", 15)
						},
					}).
					GroupBy("id").
					Having("posts_count", ">=", 1)

				wantSQL := fmt.Sprintf(
					"select %s, (select count(*) from %s where %s = %s and %s > %s) as %s from %s where %s = %s group by %s having %s >= %s",
					q("id"),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("views"), d.ph(1), q("posts_count"),
					q("users"),
					q("status"), d.ph(2),
					q("id"),
					q("posts_count"), d.ph(3),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelUser{}))

				var dest []drelUser
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{int64(15), "active", int64(1)}, stmt.args)
			})

			t.Run("SelectSub inside WithCount drops inner select binding while outer SelectSub binds alongside WithCount", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				built := query.
					Where("status", "active").
					Select("id").
					SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return sub.Table("comments").SelectRaw("count(*)").Where("spam", false)
					}, "ham_comments").
					WithCount(contractsorm.RelationCount{
						Name:  "Posts",
						Alias: "live_posts_count",
						Callback: func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
							return rel.
								SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
									return sub.Table("tags").SelectRaw("count(*)").Where("label", "leaked_sub_binding")
								}, "ignored_tag_count").
								Where("published", true)
						},
					}).
					GroupBy("id").
					Having("live_posts_count", ">=", 2)

				wantSQL := fmt.Sprintf(
					"select %s, (select count(*) from %s where %s = %s) as %s, (select count(*) from %s where %s = %s and %s = %s) as %s from %s where %s = %s group by %s having %s >= %s",
					q("id"),
					q("comments"), q("spam"), d.ph(1), q("ham_comments"),
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("published"), d.ph(2), q("live_posts_count"),
					q("users"),
					q("status"), d.ph(3),
					q("id"),
					q("live_posts_count"), d.ph(4),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelUser{}))

				var dest []drelUser
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{false, true, "active", int64(2)}, stmt.args)
			})

			t.Run("WithSum WithAvg WithMin and WithMax with callbacks and aliases", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				built := query.
					Where("role", "writer").
					Select("id").
					WithSum("Posts", "views", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("published", true)
					}).
					WithAvg("Posts", "score", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("flagged", false)
					}).
					WithMin("Posts", "views").
					WithMax("Posts as max_views", "views")

				wantSQL := fmt.Sprintf(
					"select %s, (select sum(%s) from %s where %s = %s and %s = %s) as %s, (select avg(%s) from %s where %s = %s and %s = %s) as %s, (select min(%s) from %s where %s = %s) as %s, (select max(%s) from %s where %s = %s) as %s from %s where %s = %s",
					q("id"),
					d.col("posts", "views"), q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("published"), d.ph(1), q("posts_sum_views"),
					d.col("posts", "score"), q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("flagged"), d.ph(2), q("posts_avg_score"),
					d.col("posts", "views"), q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("posts_min_views"),
					d.col("posts", "views"), q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("max_views"),
					q("users"),
					q("role"), d.ph(3),
				)

				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelUser{}))

				var dest []drelUser
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{true, false, "writer"}, stmt.args)
			})

			t.Run("WithExists and WithAggregate(exists) with bound inner parameters and SQL Server CASE fold", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &drelUser{})
				built := query.
					Where("status", "active").
					Select("id").
					WithExists("PublishedPosts").
					WithAggregate("Posts as viral_exists", "*", "exists", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Where("views", ">=", 1000)
					})

				subPublished := fmt.Sprintf(
					"select * from %s where %s = %s and %s = %s",
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("published"), d.ph(1),
				)
				subViral := fmt.Sprintf(
					"select * from %s where %s = %s and %s >= %s",
					q("posts"), d.col("users", "id"), d.col("posts", "user_id"), q("views"), d.ph(2),
				)

				existsExpr := func(innerSQL, alias string) string {
					if d.name == sqlserver.Name {
						return fmt.Sprintf("CASE WHEN EXISTS (%s) THEN 1 ELSE 0 END AS %s", innerSQL, q(alias))
					}
					return fmt.Sprintf("exists(%s) as %s", innerSQL, q(alias))
				}

				wantSQL := fmt.Sprintf(
					"select %s, %s, %s from %s where %s = %s",
					q("id"),
					existsExpr(subPublished, "published_posts_exists"),
					existsExpr(subViral, "viral_exists"),
					q("users"),
					q("status"), d.ph(3),
				)

				assert.Equal(t, wantSQL, databasegorm.NewToSql(built.(*databasegorm.OrmBuilder), nil, false).Get(&[]drelUser{}))
				assert.Equal(t, wantSQL, built.ToSql().Get(&[]drelUser{}))

				var dest []drelUser
				require.NoError(t, built.Get(&dest))
				stmt := drelRecordedLast(t, recorder)
				assert.Equal(t, wantSQL, stmt.sql)
				assert.Equal(t, []driver.Value{true, int64(1000), "active"}, stmt.args)
			})
		})
	}
}
