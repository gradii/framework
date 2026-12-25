package gorm

import (
	"database/sql/driver"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/mysql"
	"github.com/gradii/postgres"
	"github.com/gradii/sqlite"
	"github.com/gradii/sqlserver"
)

type domeDialectSpec struct {
	name    string
	dialect func() contractsdriver.Dialect
	quote   func(string) string
	ph      func(int) string
}

func domeAllDialects() []domeDialectSpec {
	return []domeDialectSpec{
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

func (d domeDialectSpec) col(table, column string) string {
	if column == "*" {
		return d.quote(table) + ".*"
	}
	return d.quote(table) + "." + d.quote(column)
}

func (d domeDialectSpec) selectLimitOne(selectCols, rest string) string {
	if d.name == sqlserver.Name {
		return "select top 1 " + selectCols + " " + rest
	}
	return "select " + selectCols + " " + rest + " limit 1"
}

func domeUseCleanMorphMap(t *testing.T) {
	t.Helper()
	morphmap.Reset()
	morphmap.RequireMorphMap(false)
	t.Cleanup(func() {
		morphmap.Reset()
		morphmap.RequireMorphMap(false)
	})
}

func domeRecordedAll(t *testing.T, recorder *dialectRecorder) []recordedStatement {
	t.Helper()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	require.NotEmpty(t, recorder.stmts, "expected recorded SQL statements")
	out := make([]recordedStatement, len(recorder.stmts))
	copy(out, recorder.stmts)
	return out
}

func domeRecordedLast(t *testing.T, recorder *dialectRecorder) recordedStatement {
	t.Helper()
	all := domeRecordedAll(t, recorder)
	return all[len(all)-1]
}

// --- Models for OfMany & Eager Loading ---------------------------------------

type domeProfile struct {
	ID     uint   `gorm:"column:id;primaryKey"`
	UserID uint   `gorm:"column:user_id"`
	Bio    string `gorm:"column:bio"`
}

func (domeProfile) TableName() string { return "profiles" }

type domeImage struct {
	ID            uint   `gorm:"column:id;primaryKey"`
	ImageableID   uint   `gorm:"column:imageable_id"`
	ImageableType string `gorm:"column:imageable_type"`
	URL           string `gorm:"column:url"`
}

func (domeImage) TableName() string { return "images" }

type domePost struct {
	ID        uint      `gorm:"column:id;primaryKey"`
	UserID    uint      `gorm:"column:user_id"`
	Title     string    `gorm:"column:title"`
	Category  string    `gorm:"column:category"`
	Status    string    `gorm:"column:status"`
	Published bool      `gorm:"column:published"`
	UpdatedAt string    `gorm:"column:updated_at"`
	Author    *domeUser `gorm:"-"`
}

func (domePost) TableName() string { return "posts" }

func (domePost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Author": contractsorm.BelongsTo{
			Related:    &domeUser{},
			ForeignKey: "user_id",
			OwnerKey:   "id",
		},
	}
}

type domeRoleUserPivot struct {
	UserID   uint   `gorm:"column:user_id"`
	RoleID   uint   `gorm:"column:role_id"`
	Priority string `gorm:"column:priority"`
}

func (domeRoleUserPivot) TableName() string { return "role_user" }

type domeRole struct {
	ID    uint              `gorm:"column:id;primaryKey"`
	Name  string            `gorm:"column:name"`
	Pivot domeRoleUserPivot `gorm:"-"`
}

func (domeRole) TableName() string { return "roles" }

type domeUser struct {
	ID                     uint         `gorm:"column:id;primaryKey"`
	CountryID              uint         `gorm:"column:country_id"`
	Name                   string       `gorm:"column:name"`
	Profile                *domeProfile `gorm:"-"`
	Image                  *domeImage   `gorm:"-"`
	LatestImage            *domeImage   `gorm:"-"`
	Posts                  []*domePost  `gorm:"-"`
	Roles                  []*domeRole  `gorm:"-"`
	LatestPost             *domePost    `gorm:"-"`
	OldestPost             *domePost    `gorm:"-"`
	LatestUpdatedPost      *domePost    `gorm:"-"`
	ConstrainedLatest      *domePost    `gorm:"-"`
	ConstrainedMultiLatest *domePost    `gorm:"-"`
}

func (domeUser) TableName() string { return "users" }

func (domeUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Profile": contractsorm.HasOne{
			Related:    &domeProfile{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"Image": contractsorm.MorphOne{
			Related:  &domeImage{},
			Name:     "imageable",
			LocalKey: "id",
		},
		"LatestImage": contractsorm.MorphOne{
			Related:  &domeImage{},
			Name:     "imageable",
			LocalKey: "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.LatestOfMany()
			},
		},
		"Posts": contractsorm.HasMany{
			Related:    &domePost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"Roles": contractsorm.Many2Many{
			Related:         &domeRole{},
			Table:           "role_user",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "role_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
		"LatestPost": contractsorm.HasOne{
			Related:    &domePost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.LatestOfMany()
			},
		},
		"OldestPost": contractsorm.HasOne{
			Related:    &domePost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OldestOfMany()
			},
		},
		"LatestUpdatedPost": contractsorm.HasOne{
			Related:    &domePost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "updated_at", Aggregate: "max"},
					{Column: "id", Aggregate: "max"},
				})
			},
		},
		"ConstrainedLatest": contractsorm.HasOne{
			Related:    &domePost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfManyColumns(
					[]contractsorm.OfManyColumn{{Column: "id", Aggregate: "max"}},
					func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return sub.Where("category", "tech")
					},
				)
			},
		},
		"ConstrainedMultiLatest": contractsorm.HasOne{
			Related:    &domePost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfManyColumns(
					[]contractsorm.OfManyColumn{
						{Column: "updated_at", Aggregate: "max"},
						{Column: "id", Aggregate: "max"},
					},
					func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return sub.Where("category", "tech")
					},
				)
			},
		},
	}
}

type domeCountry struct {
	ID                uint        `gorm:"column:id;primaryKey"`
	Name              string      `gorm:"column:name"`
	ThroughPosts      []*domePost `gorm:"-"`
	LatestThroughPost *domePost   `gorm:"-"`
}

func (domeCountry) TableName() string { return "countries" }

func (domeCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"ThroughPosts": contractsorm.HasManyThrough{
			Related:        &domePost{},
			Through:        &domeUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
		"LatestThroughPost": contractsorm.HasOneThrough{
			Related:        &domePost{},
			Through:        &domeUser{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.LatestOfMany()
			},
		},
	}
}

// --- MorphTo models with custom primary keys ---------------------------------

type domeMorphPost struct {
	PostID uint   `gorm:"column:post_id;primaryKey"`
	Title  string `gorm:"column:title"`
}

func (domeMorphPost) TableName() string { return "morph_posts" }

type domeMorphVideo struct {
	VideoID uint   `gorm:"column:video_id;primaryKey"`
	Title   string `gorm:"column:title"`
}

func (domeMorphVideo) TableName() string { return "morph_videos" }

type domeMorphComment struct {
	ID              uint   `gorm:"column:id;primaryKey"`
	CommentableType string `gorm:"column:commentable_type"`
	CommentableID   uint   `gorm:"column:commentable_id"`
	Commentable     any    `gorm:"-"`
}

func (domeMorphComment) TableName() string { return "morph_comments" }

func (domeMorphComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:       "commentable",
			TypeColumn: "commentable_type",
			IDColumn:   "commentable_id",
		},
	}
}

// =============================================================================
// 1. OfMany (HasOne, MorphOne, HasOneThrough) across all 4 dialects
// =============================================================================

func TestDialectOfManySQL_RelatedFirstAndGetAcrossDialects(t *testing.T) {
	for _, d := range domeAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote
			parentUser := domeUser{ID: 7}
			parentCountry := domeCountry{ID: 3}

			t.Run("HasOne single-column LatestOfMany and OldestOfMany ToSql Get First and recorded args", func(t *testing.T) {
				for _, tc := range []struct {
					relation  string
					alias     string
					aggregate string
				}{
					{relation: "LatestPost", alias: "latest_post", aggregate: "MAX"},
					{relation: "OldestPost", alias: "oldest_post", aggregate: "MIN"},
				} {
					t.Run(tc.relation, func(t *testing.T) {
						query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
						rel := query.Related(&parentUser, tc.relation)

						selectCols := d.col("posts", "*")
						body := fmt.Sprintf(
							"from %s inner join (select %s(%s) as %s, %s from %s where %s = %s and %s is not null group by %s) as %s on %s = %s and %s = %s where %s = %s and %s is not null",
							q("posts"),
							tc.aggregate, d.col("posts", "id"), q("id_aggregate"), d.col("posts", "user_id"),
							q("posts"),
							d.col("posts", "user_id"), d.ph(1), d.col("posts", "user_id"),
							d.col("posts", "user_id"),
							q(tc.alias),
							d.col(tc.alias, "id_aggregate"), d.col("posts", "id"),
							d.col(tc.alias, "user_id"), d.col("posts", "user_id"),
							d.col("posts", "user_id"), d.ph(2), d.col("posts", "user_id"),
						)

						wantGet := "select " + selectCols + " " + body
						wantFirst := d.selectLimitOne(selectCols, body)

						assert.Equal(t, wantGet, rel.ToSql().Get(&[]domePost{}))
						assert.Equal(t, wantFirst, rel.ToSql().First(&domePost{}))

						var gotFirst domePost
						require.NoError(t, rel.First(&gotFirst))
						stmt := domeRecordedLast(t, recorder)
						assert.Equal(t, wantFirst, stmt.sql)
						assert.Equal(t, []driver.Value{int64(7), int64(7)}, stmt.args)
					})
				}
			})

			t.Run("HasOne multi-column OfManyColumns updated_at + id nested aggregate joins", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
				rel := query.Related(&parentUser, "LatestUpdatedPost")

				alias := "latest_updated_post"
				innerSub := fmt.Sprintf(
					"select max(%s) as %s, %s from %s where %s = %s and %s is not null group by %s",
					d.col("posts", "updated_at"), q("updated_at_aggregate"), d.col("posts", "user_id"),
					q("posts"),
					d.col("posts", "user_id"), d.ph(1), d.col("posts", "user_id"),
					d.col("posts", "user_id"),
				)
				outerSub := fmt.Sprintf(
					"select max(%s) as %s, min(%s) as %s, %s from %s inner join (%s) as %s on %s = %s and %s = %s group by %s",
					d.col("posts", "id"), q("id_aggregate"),
					d.col("posts", "updated_at"), q("updated_at_aggregate"),
					d.col("posts", "user_id"),
					q("posts"),
					innerSub, q(alias),
					d.col(alias, "updated_at_aggregate"), d.col("posts", "updated_at"),
					d.col(alias, "user_id"), d.col("posts", "user_id"),
					d.col("posts", "user_id"),
				)
				selectCols := d.col("posts", "*")
				body := fmt.Sprintf(
					"from %s inner join (%s) as %s on %s = %s and %s = %s and %s = %s where %s = %s and %s is not null",
					q("posts"),
					outerSub, q(alias),
					d.col(alias, "id_aggregate"), d.col("posts", "id"),
					d.col(alias, "updated_at_aggregate"), d.col("posts", "updated_at"),
					d.col(alias, "user_id"), d.col("posts", "user_id"),
					d.col("posts", "user_id"), d.ph(2), d.col("posts", "user_id"),
				)

				wantGet := "select " + selectCols + " " + body
				wantFirst := d.selectLimitOne(selectCols, body)

				assert.Equal(t, wantGet, rel.ToSql().Get(&[]domePost{}))
				assert.Equal(t, wantFirst, rel.ToSql().First(&domePost{}))

				var dest []domePost
				require.NoError(t, rel.Get(&dest))
				stmt := domeRecordedLast(t, recorder)
				assert.Equal(t, wantGet, stmt.sql)
				assert.Equal(t, []driver.Value{int64(7), int64(7)}, stmt.args)
			})

			t.Run("HasOne OfMany with inner constraint closure and outer Where binding order", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
				rel := query.Related(&parentUser, "ConstrainedLatest").Where("status", "published")

				alias := "constrained_latest"
				selectCols := d.col("posts", "*")
				body := fmt.Sprintf(
					"from %s inner join (select max(%s) as %s, %s from %s where %s = %s and %s = %s and %s is not null group by %s) as %s on %s = %s and %s = %s where %s = %s and %s is not null and %s = %s",
					q("posts"),
					d.col("posts", "id"), q("id_aggregate"), d.col("posts", "user_id"),
					q("posts"),
					q("category"), d.ph(1),
					d.col("posts", "user_id"), d.ph(2), d.col("posts", "user_id"),
					d.col("posts", "user_id"),
					q(alias),
					d.col(alias, "id_aggregate"), d.col("posts", "id"),
					d.col(alias, "user_id"), d.col("posts", "user_id"),
					d.col("posts", "user_id"), d.ph(3), d.col("posts", "user_id"),
					q("status"), d.ph(4),
				)

				wantGet := "select " + selectCols + " " + body
				wantFirst := d.selectLimitOne(selectCols, body)

				assert.Equal(t, wantGet, rel.ToSql().Get(&[]domePost{}))
				assert.Equal(t, wantFirst, rel.ToSql().First(&domePost{}))

				var firstPost domePost
				require.NoError(t, rel.First(&firstPost))
				stmt := domeRecordedLast(t, recorder)
				assert.Equal(t, wantFirst, stmt.sql)
				// Inner join bindings ("tech", 7) precede outer where bindings (7, "published").
				assert.Equal(t, []driver.Value{"tech", int64(7), int64(7), "published"}, stmt.args)

				// Multi-column OfManyColumns(updated_at, id) with inner constraint closure + outer Where:
				// closure condition runs in both aggregate levels ($1, $2 in innermost join; $3 in outer
				// aggregate where; $4, $5 on outer query where).
				qMulti, recMulti := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
				relMulti := qMulti.Related(&parentUser, "ConstrainedMultiLatest").Where("status", "published")
				multiAlias := "constrained_multi_latest"
				multiInner := fmt.Sprintf(
					"select max(%s) as %s, %s from %s where %s = %s and %s = %s and %s is not null group by %s",
					d.col("posts", "updated_at"), q("updated_at_aggregate"), d.col("posts", "user_id"),
					q("posts"),
					q("category"), d.ph(1),
					d.col("posts", "user_id"), d.ph(2), d.col("posts", "user_id"),
					d.col("posts", "user_id"),
				)
				multiOuterSub := fmt.Sprintf(
					"select max(%s) as %s, min(%s) as %s, %s from %s inner join (%s) as %s on %s = %s and %s = %s where %s = %s group by %s",
					d.col("posts", "id"), q("id_aggregate"),
					d.col("posts", "updated_at"), q("updated_at_aggregate"),
					d.col("posts", "user_id"),
					q("posts"),
					multiInner, q(multiAlias),
					d.col(multiAlias, "updated_at_aggregate"), d.col("posts", "updated_at"),
					d.col(multiAlias, "user_id"), d.col("posts", "user_id"),
					q("category"), d.ph(3),
					d.col("posts", "user_id"),
				)
				multiBody := fmt.Sprintf(
					"from %s inner join (%s) as %s on %s = %s and %s = %s and %s = %s where %s = %s and %s is not null and %s = %s",
					q("posts"),
					multiOuterSub, q(multiAlias),
					d.col(multiAlias, "id_aggregate"), d.col("posts", "id"),
					d.col(multiAlias, "updated_at_aggregate"), d.col("posts", "updated_at"),
					d.col(multiAlias, "user_id"), d.col("posts", "user_id"),
					d.col("posts", "user_id"), d.ph(4), d.col("posts", "user_id"),
					q("status"), d.ph(5),
				)
				wantMultiGet := "select " + selectCols + " " + multiBody
				assert.Equal(t, wantMultiGet, relMulti.ToSql().Get(&[]domePost{}))

				var multiDest []domePost
				require.NoError(t, relMulti.Get(&multiDest))
				stmtMulti := domeRecordedLast(t, recMulti)
				assert.Equal(t, wantMultiGet, stmtMulti.sql)
				assert.Equal(t, []driver.Value{"tech", int64(7), "tech", int64(7), "published"}, stmtMulti.args)
			})

			t.Run("MorphOne LatestOfMany groups by morph id and morph type and binds join before outer where", func(t *testing.T) {
				domeUseCleanMorphMap(t)

				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
				rel := query.Related(&parentUser, "LatestImage")

				alias := "latest_image"
				selectCols := d.col("images", "*")
				body := fmt.Sprintf(
					"from %s inner join (select MAX(%s) as %s, %s, %s from %s where %s = %s and %s = %s and %s is not null group by %s, %s) as %s on %s = %s and %s = %s and %s = %s where %s = %s and %s = %s and %s is not null",
					q("images"),
					d.col("images", "id"), q("id_aggregate"),
					d.col("images", "imageable_id"), d.col("images", "imageable_type"),
					q("images"),
					d.col("images", "imageable_type"), d.ph(1),
					d.col("images", "imageable_id"), d.ph(2),
					d.col("images", "imageable_id"),
					d.col("images", "imageable_id"), d.col("images", "imageable_type"),
					q(alias),
					d.col(alias, "id_aggregate"), d.col("images", "id"),
					d.col(alias, "imageable_type"), d.col("images", "imageable_type"),
					d.col(alias, "imageable_id"), d.col("images", "imageable_id"),
					d.col("images", "imageable_type"), d.ph(3),
					d.col("images", "imageable_id"), d.ph(4),
					d.col("images", "imageable_id"),
				)

				wantGet := "select " + selectCols + " " + body
				wantFirst := d.selectLimitOne(selectCols, body)

				assert.Equal(t, wantGet, rel.ToSql().Get(&[]domeImage{}))
				assert.Equal(t, wantFirst, rel.ToSql().First(&domeImage{}))

				var img domeImage
				require.NoError(t, rel.First(&img))
				stmt := domeRecordedLast(t, recorder)
				assert.Equal(t, wantFirst, stmt.sql)
				assert.Equal(t, []driver.Value{"users", int64(7), "users", int64(7)}, stmt.args)
			})

			t.Run("HasOneThrough LatestOfMany projects laravel_through_key and binds inner join before outer where", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeCountry{})
				rel := query.Related(&parentCountry, "LatestThroughPost").Where("posts.published", true)

				alias := "latest_through_post"
				selectCols := fmt.Sprintf("%s, %s as %s", d.col("posts", "*"), d.col("users", "country_id"), q("laravel_through_key"))
				body := fmt.Sprintf(
					"from %s inner join %s on %s = %s inner join (select MAX(%s) as %s, %s from %s inner join %s on %s = %s where %s = %s group by %s) as %s on %s = %s and %s = %s where %s = %s and %s = %s",
					q("posts"),
					q("users"), d.col("users", "id"), d.col("posts", "user_id"),
					d.col("posts", "id"), q("id_aggregate"), d.col("users", "country_id"),
					q("posts"), q("users"), d.col("users", "id"), d.col("posts", "user_id"),
					d.col("users", "country_id"), d.ph(1),
					d.col("users", "country_id"),
					q(alias),
					d.col(alias, "id_aggregate"), d.col("posts", "id"),
					d.col(alias, "country_id"), d.col("users", "country_id"),
					d.col("users", "country_id"), d.ph(2),
					d.col("posts", "published"), d.ph(3),
				)

				wantGet := "select " + selectCols + " " + body
				wantFirst := d.selectLimitOne(selectCols, body)

				assert.Equal(t, wantGet, rel.ToSql().Get(&[]domePost{}))
				assert.Equal(t, wantFirst, rel.ToSql().First(&domePost{}))

				var post domePost
				require.NoError(t, rel.First(&post))
				stmt := domeRecordedLast(t, recorder)
				assert.Equal(t, wantFirst, stmt.sql)
				assert.Equal(t, []driver.Value{int64(3), int64(3), true}, stmt.args)
			})
		})
	}
}

// =============================================================================
// 2. Eager Loading With(...) SQL across all 4 dialects
// =============================================================================

func TestDialectEagerSQL_AllRelationKindsAcrossDialects(t *testing.T) {
	for _, d := range domeAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote

			t.Run("HasOne HasMany MorphOne and BelongsToMany pivot aliases", func(t *testing.T) {
				domeUseCleanMorphMap(t)

				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
				recorder.returnRows("from "+q("users"),
					[]string{"id", "country_id", "name"},
					[]driver.Value{int64(1), int64(10), "Alice"},
					[]driver.Value{int64(2), int64(10), "Bob"},
				)
				recorder.returnRows("from "+q("profiles"),
					[]string{"id", "user_id", "bio"},
					[]driver.Value{int64(100), int64(1), "Gopher"},
				)
				recorder.returnRows("from "+q("posts"),
					[]string{"id", "user_id", "title"},
					[]driver.Value{int64(200), int64(1), "First"},
					[]driver.Value{int64(201), int64(2), "Second"},
				)
				recorder.returnRows("from "+q("images"),
					[]string{"id", "imageable_id", "imageable_type", "url"},
					[]driver.Value{int64(300), int64(2), "users", "https://example.test/2.png"},
				)
				recorder.returnRows("from "+q("roles"),
					[]string{"id", "name", "pivot_user_id", "pivot_role_id", "pivot_priority"},
					[]driver.Value{int64(400), "admin", int64(1), int64(400), "high"},
				)

				var users []domeUser
				require.NoError(t, query.
					With("Profile", "Posts", "Image", "Roles").
					Get(&users))

				require.Len(t, users, 2)
				require.NotNil(t, users[0].Profile)
				assert.Equal(t, "Gopher", users[0].Profile.Bio)
				require.Len(t, users[0].Posts, 1)
				require.NotNil(t, users[1].Image)
				require.Len(t, users[0].Roles, 1)
				assert.Equal(t, "high", users[0].Roles[0].Pivot.Priority)

				stmts := domeRecordedAll(t, recorder)
				require.Len(t, stmts, 5)

				assert.Equal(t, fmt.Sprintf("select * from %s", q("users")), stmts[0].sql)
				assert.Empty(t, stmts[0].args)

				assert.Equal(t,
					fmt.Sprintf("select * from %s where %s in (%s, %s)",
						q("profiles"), d.col("profiles", "user_id"), d.ph(1), d.ph(2)),
					stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(1), int64(2)}, stmts[1].args)

				assert.Equal(t,
					fmt.Sprintf("select * from %s where %s in (%s, %s)",
						q("posts"), d.col("posts", "user_id"), d.ph(1), d.ph(2)),
					stmts[2].sql)
				assert.Equal(t, []driver.Value{int64(1), int64(2)}, stmts[2].args)

				assert.Equal(t,
					fmt.Sprintf("select * from %s where %s in (%s, %s) and %s = %s",
						q("images"), d.col("images", "imageable_id"), d.ph(1), d.ph(2),
						d.col("images", "imageable_type"), d.ph(3)),
					stmts[3].sql)
				assert.Equal(t, []driver.Value{int64(1), int64(2), "users"}, stmts[3].args)

				assert.Equal(t,
					fmt.Sprintf("select %s, %s as %s, %s as %s, %s as %s from %s inner join %s ON %s = %s where %s in (%s, %s)",
						d.col("roles", "*"),
						d.col("role_user", "user_id"), q("pivot_user_id"),
						d.col("role_user", "role_id"), q("pivot_role_id"),
						d.col("role_user", "priority"), q("pivot_priority"),
						q("roles"), q("role_user"),
						d.col("role_user", "role_id"), d.col("roles", "id"),
						d.col("role_user", "user_id"), d.ph(1), d.ph(2)),
					stmts[4].sql)
				assert.Equal(t, []driver.Value{int64(1), int64(2)}, stmts[4].args)
			})

			t.Run("BelongsTo eager load deduplicates foreign keys", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domePost{})
				recorder.returnRows("from "+q("posts"),
					[]string{"id", "user_id", "title"},
					[]driver.Value{int64(10), int64(7), "A"},
					[]driver.Value{int64(11), int64(8), "B"},
					[]driver.Value{int64(12), int64(7), "C"},
				)
				recorder.returnRows("from "+q("users"),
					[]string{"id", "name"},
					[]driver.Value{int64(7), "Alice"},
					[]driver.Value{int64(8), "Bob"},
				)

				var posts []domePost
				require.NoError(t, query.With("Author").Get(&posts))
				require.Len(t, posts, 3)
				require.NotNil(t, posts[0].Author)
				assert.Equal(t, "Alice", posts[0].Author.Name)
				require.NotNil(t, posts[1].Author)
				assert.Equal(t, "Bob", posts[1].Author.Name)

				stmts := domeRecordedAll(t, recorder)
				require.Len(t, stmts, 2)
				assert.Equal(t,
					fmt.Sprintf("select * from %s where %s in (%s, %s)",
						q("users"), d.col("users", "id"), d.ph(1), d.ph(2)),
					stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(7), int64(8)}, stmts[1].args)
			})

			t.Run("MorphTo eager load buckets two morph types with custom primary keys", func(t *testing.T) {
				domeUseCleanMorphMap(t)
				morphmap.Register(map[string]any{
					"post_type":  &domeMorphPost{},
					"video_type": &domeMorphVideo{},
				})

				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeMorphComment{})
				recorder.returnRows("from "+q("morph_comments"),
					[]string{"id", "commentable_type", "commentable_id"},
					[]driver.Value{int64(1), "post_type", int64(11)},
					[]driver.Value{int64(2), "video_type", int64(21)},
					[]driver.Value{int64(3), "post_type", int64(12)},
					[]driver.Value{int64(4), "video_type", int64(22)},
				)
				recorder.returnRows("from "+q("morph_posts"),
					[]string{"post_id", "title"},
					[]driver.Value{int64(11), "Post 11"},
					[]driver.Value{int64(12), "Post 12"},
				)
				recorder.returnRows("from "+q("morph_videos"),
					[]string{"video_id", "title"},
					[]driver.Value{int64(21), "Video 21"},
					[]driver.Value{int64(22), "Video 22"},
				)

				var comments []domeMorphComment
				require.NoError(t, query.With("Commentable").Get(&comments))
				require.Len(t, comments, 4)
				assert.Equal(t, "Post 11", comments[0].Commentable.(*domeMorphPost).Title)
				assert.Equal(t, "Video 21", comments[1].Commentable.(*domeMorphVideo).Title)
				assert.Equal(t, "Post 12", comments[2].Commentable.(*domeMorphPost).Title)
				assert.Equal(t, "Video 22", comments[3].Commentable.(*domeMorphVideo).Title)

				stmts := domeRecordedAll(t, recorder)
				require.Len(t, stmts, 3)

				assert.Equal(t,
					fmt.Sprintf("select * from %s where %s in (%s, %s)",
						q("morph_posts"), d.col("morph_posts", "post_id"), d.ph(1), d.ph(2)),
					stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(11), int64(12)}, stmts[1].args)

				assert.Equal(t,
					fmt.Sprintf("select * from %s where %s in (%s, %s)",
						q("morph_videos"), d.col("morph_videos", "video_id"), d.ph(1), d.ph(2)),
					stmts[2].sql)
				assert.Equal(t, []driver.Value{int64(21), int64(22)}, stmts[2].args)
			})

			t.Run("HasManyThrough eager load projects laravel_through_key", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeCountry{})
				recorder.returnRows("from "+q("countries"),
					[]string{"id", "name"},
					[]driver.Value{int64(1), "DE"},
					[]driver.Value{int64(2), "FR"},
				)
				recorder.returnRows("from "+q("posts"),
					[]string{"id", "user_id", "title", "laravel_through_key"},
					[]driver.Value{int64(50), int64(5), "Berlin Post", int64(1)},
					[]driver.Value{int64(51), int64(6), "Paris Post", int64(2)},
				)

				var countries []domeCountry
				require.NoError(t, query.With("ThroughPosts").Get(&countries))
				require.Len(t, countries, 2)
				require.Len(t, countries[0].ThroughPosts, 1)
				assert.Equal(t, "Berlin Post", countries[0].ThroughPosts[0].Title)
				require.Len(t, countries[1].ThroughPosts, 1)
				assert.Equal(t, "Paris Post", countries[1].ThroughPosts[0].Title)

				stmts := domeRecordedAll(t, recorder)
				require.Len(t, stmts, 2)
				assert.Equal(t,
					fmt.Sprintf("select %s, %s as %s from %s inner join %s on %s = %s where %s in (%s, %s)",
						d.col("posts", "*"),
						d.col("users", "country_id"), q("laravel_through_key"),
						q("posts"), q("users"),
						d.col("users", "id"), d.col("posts", "user_id"),
						d.col("users", "country_id"), d.ph(1), d.ph(2)),
					stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(1), int64(2)}, stmts[1].args)
			})

			t.Run("Eager With on OfMany HasOne MorphOne and HasOneThrough moves in-list inside aggregate subquery", func(t *testing.T) {
				domeUseCleanMorphMap(t)

				qUser, recUser := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
				recUser.returnRows("from "+q("users"),
					[]string{"id", "name"},
					[]driver.Value{int64(1), "Alice"},
					[]driver.Value{int64(2), "Bob"},
				)
				recUser.returnRows("from "+q("posts"),
					[]string{"id", "user_id", "title"},
					[]driver.Value{int64(99), int64(1), "Newest"},
				)
				recUser.returnRows("from "+q("images"),
					[]string{"id", "imageable_id", "imageable_type", "url"},
					[]driver.Value{int64(88), int64(2), "users", "https://example.test/latest.png"},
				)

				var users []domeUser
				require.NoError(t, qUser.With("ConstrainedLatest", "LatestImage").Get(&users))
				require.Len(t, users, 2)
				require.NotNil(t, users[0].ConstrainedLatest)
				assert.Equal(t, "Newest", users[0].ConstrainedLatest.Title)
				require.NotNil(t, users[1].LatestImage)

				userStmts := domeRecordedAll(t, recUser)
				require.Len(t, userStmts, 3)

				assert.Equal(t,
					fmt.Sprintf(
						"select %s from %s inner join (select max(%s) as %s, %s from %s where %s = %s and %s in (1, 2) group by %s) as %s on %s = %s and %s = %s",
						d.col("posts", "*"), q("posts"),
						d.col("posts", "id"), q("id_aggregate"), d.col("posts", "user_id"),
						q("posts"),
						q("category"), d.ph(1),
						d.col("posts", "user_id"),
						d.col("posts", "user_id"),
						q("constrained_latest"),
						d.col("constrained_latest", "id_aggregate"), d.col("posts", "id"),
						d.col("constrained_latest", "user_id"), d.col("posts", "user_id"),
					),
					userStmts[1].sql)
				assert.Equal(t, []driver.Value{"tech"}, userStmts[1].args)

				assert.Equal(t,
					fmt.Sprintf(
						"select %s from %s inner join (select MAX(%s) as %s, %s, %s from %s where %s in (1, 2) and %s = %s group by %s, %s) as %s on %s = %s and %s = %s and %s = %s",
						d.col("images", "*"), q("images"),
						d.col("images", "id"), q("id_aggregate"),
						d.col("images", "imageable_id"), d.col("images", "imageable_type"),
						q("images"),
						d.col("images", "imageable_id"),
						d.col("images", "imageable_type"), d.ph(1),
						d.col("images", "imageable_id"), d.col("images", "imageable_type"),
						q("latest_image"),
						d.col("latest_image", "id_aggregate"), d.col("images", "id"),
						d.col("latest_image", "imageable_type"), d.col("images", "imageable_type"),
						d.col("latest_image", "imageable_id"), d.col("images", "imageable_id"),
					),
					userStmts[2].sql)
				assert.Equal(t, []driver.Value{"users"}, userStmts[2].args)

				qCountry, recCountry := newRecordingDialectQuery(t, d.dialect(), d.name, &domeCountry{})
				recCountry.returnRows("from "+q("countries"),
					[]string{"id", "name"},
					[]driver.Value{int64(1), "DE"},
					[]driver.Value{int64(2), "FR"},
				)
				recCountry.returnRows("from "+q("posts"),
					[]string{"id", "user_id", "title", "laravel_through_key"},
					[]driver.Value{int64(55), int64(5), "Latest Berlin", int64(1)},
				)

				var countries []domeCountry
				require.NoError(t, qCountry.With("LatestThroughPost").Get(&countries))
				require.Len(t, countries, 2)
				require.NotNil(t, countries[0].LatestThroughPost)
				assert.Equal(t, "Latest Berlin", countries[0].LatestThroughPost.Title)

				countryStmts := domeRecordedAll(t, recCountry)
				require.Len(t, countryStmts, 2)
				assert.Equal(t,
					fmt.Sprintf(
						"select %s, %s as %s from %s inner join %s on %s = %s inner join (select MAX(%s) as %s, %s from %s inner join %s on %s = %s where %s in (1, 2) group by %s) as %s on %s = %s and %s = %s",
						d.col("posts", "*"),
						d.col("users", "country_id"), q("laravel_through_key"),
						q("posts"), q("users"), d.col("users", "id"), d.col("posts", "user_id"),
						d.col("posts", "id"), q("id_aggregate"), d.col("users", "country_id"),
						q("posts"), q("users"), d.col("users", "id"), d.col("posts", "user_id"),
						d.col("users", "country_id"),
						d.col("users", "country_id"),
						q("latest_through_post"),
						d.col("latest_through_post", "id_aggregate"), d.col("posts", "id"),
						d.col("latest_through_post", "country_id"), d.col("users", "country_id"),
					),
					countryStmts[1].sql)
				assert.Empty(t, countryStmts[1].args)
			})
		})
	}
}

func TestDialectEagerSQL_PerParentGroupLimitAcrossDialects(t *testing.T) {
	for _, d := range domeAllDialects() {
		t.Run(d.name, func(t *testing.T) {
			q := d.quote

			defaultWindowOrder := ""
			if d.name == sqlserver.Name {
				defaultWindowOrder = " order by (select 0)"
			}

			t.Run("HasMany With(Posts, Limit(2).Where(...).OrderBy(id)) folds window order and rebinds placeholders", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
				recorder.returnRows("from "+q("users"),
					[]string{"id", "name"},
					[]driver.Value{int64(1), "Alice"},
					[]driver.Value{int64(2), "Bob"},
				)
				recorder.returnRows("partition by "+d.col("posts", "user_id"),
					[]string{"id", "user_id", "title"},
					[]driver.Value{int64(10), int64(1), "P1"},
					[]driver.Value{int64(11), int64(1), "P2"},
					[]driver.Value{int64(20), int64(2), "Q1"},
				)

				var users []domeUser
				require.NoError(t, query.
					With("Posts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						// Relation-level Limit(2) leads the callback chain per the documented Go promotion
						// rule (contracts/database/orm/relation_query.go) so GroupLimit is activated before
						// promoted builder methods fold Where and OrderBy into the window rewrite.
						return rel.Limit(2).Where("published", true).OrderBy("id")
					}).
					Get(&users))

				require.Len(t, users, 2)
				require.Len(t, users[0].Posts, 2)
				require.Len(t, users[1].Posts, 1)

				stmts := domeRecordedAll(t, recorder)
				require.Len(t, stmts, 2)

				wantChild := fmt.Sprintf(
					"select * from (select *, row_number() over (partition by %s order by %s asc) as %s from %s where %s in (%s, %s) and %s = %s) as %s where %s <= 2 order by %s",
					d.col("posts", "user_id"), q("id"), q("laravel_row"),
					q("posts"),
					d.col("posts", "user_id"), d.ph(1), d.ph(2),
					q("published"), d.ph(3),
					q("laravel_table"),
					q("laravel_row"),
					q("laravel_row"),
				)
				assert.Equal(t, wantChild, stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(1), int64(2), true}, stmts[1].args)
			})

			t.Run("BelongsToMany With(Roles, Limit(2)) partitions by qualified foreign pivot key", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeUser{})
				recorder.returnRows("from "+q("users"),
					[]string{"id", "name"},
					[]driver.Value{int64(1), "Alice"},
					[]driver.Value{int64(2), "Bob"},
				)
				recorder.returnRows("partition by "+d.col("role_user", "user_id"),
					[]string{"id", "name", "pivot_user_id", "pivot_role_id", "pivot_priority"},
					[]driver.Value{int64(101), "admin", int64(1), int64(101), "p1"},
					[]driver.Value{int64(102), "editor", int64(1), int64(102), "p2"},
				)

				var users []domeUser
				require.NoError(t, query.
					With("Roles", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Limit(2)
					}).
					Get(&users))

				require.Len(t, users, 2)
				require.Len(t, users[0].Roles, 2)
				assert.Equal(t, "p1", users[0].Roles[0].Pivot.Priority)

				stmts := domeRecordedAll(t, recorder)
				require.Len(t, stmts, 2)

				wantChild := fmt.Sprintf(
					"select * from (select %s, %s as %s, %s as %s, %s as %s, row_number() over (partition by %s%s) as %s from %s inner join %s ON %s = %s where %s in (%s, %s)) as %s where %s <= 2 order by %s",
					d.col("roles", "*"),
					d.col("role_user", "user_id"), q("pivot_user_id"),
					d.col("role_user", "role_id"), q("pivot_role_id"),
					d.col("role_user", "priority"), q("pivot_priority"),
					d.col("role_user", "user_id"), defaultWindowOrder, q("laravel_row"),
					q("roles"), q("role_user"),
					d.col("role_user", "role_id"), d.col("roles", "id"),
					d.col("role_user", "user_id"), d.ph(1), d.ph(2),
					q("laravel_table"),
					q("laravel_row"),
					q("laravel_row"),
				)
				assert.Equal(t, wantChild, stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(1), int64(2)}, stmts[1].args)
			})

			t.Run("HasManyThrough With(ThroughPosts, Limit(2)) partitions by through first key", func(t *testing.T) {
				query, recorder := newRecordingDialectQuery(t, d.dialect(), d.name, &domeCountry{})
				recorder.returnRows("from "+q("countries"),
					[]string{"id", "name"},
					[]driver.Value{int64(1), "DE"},
					[]driver.Value{int64(2), "FR"},
				)
				recorder.returnRows("partition by "+d.col("users", "country_id"),
					[]string{"id", "user_id", "title", "laravel_through_key"},
					[]driver.Value{int64(70), int64(7), "Post A", int64(1)},
					[]driver.Value{int64(71), int64(7), "Post B", int64(1)},
				)

				var countries []domeCountry
				require.NoError(t, query.
					With("ThroughPosts", func(rel contractsorm.EngineQuery) contractsorm.EngineQuery {
						return rel.Limit(2)
					}).
					Get(&countries))

				require.Len(t, countries, 2)
				require.Len(t, countries[0].ThroughPosts, 2)
				assert.Empty(t, countries[1].ThroughPosts)

				stmts := domeRecordedAll(t, recorder)
				require.Len(t, stmts, 2)

				wantChild := fmt.Sprintf(
					"select * from (select %s, %s as %s, row_number() over (partition by %s%s) as %s from %s inner join %s on %s = %s where %s in (%s, %s)) as %s where %s <= 2 order by %s",
					d.col("posts", "*"),
					d.col("users", "country_id"), q("laravel_through_key"),
					d.col("users", "country_id"), defaultWindowOrder, q("laravel_row"),
					q("posts"), q("users"),
					d.col("users", "id"), d.col("posts", "user_id"),
					d.col("users", "country_id"), d.ph(1), d.ph(2),
					q("laravel_table"),
					q("laravel_row"),
					q("laravel_row"),
				)
				assert.Equal(t, wantChild, stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(1), int64(2)}, stmts[1].args)
			})
		})
	}
}
