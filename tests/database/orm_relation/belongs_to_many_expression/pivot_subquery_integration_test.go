package belongs_to_many_expression

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
)

type psMember struct {
	ID        uint64     `gorm:"column:id;primaryKey;autoIncrement"`
	Name      string     `gorm:"column:name"`
	Badges    []*psBadge `gorm:"-"`
	AllBadges []*psBadge `gorm:"-"`
}

func (psMember) TableName() string { return "ps_members" }

func (psMember) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		// Badges carries an OnPivotQuery using BOTH Where(col, closure) and WhereIn(col, closure)
		// subqueries — exercised across Related.Get, With, WhereHas, Sync, Detach, and UpdateExistingPivot.
		"Badges": contractsorm.Many2Many{
			Related:         &psBadge{},
			Table:           "ps_member_badges",
			ForeignPivotKey: "member_id",
			RelatedPivotKey: "badge_id",
			ParentKey:       "id",
			RelatedKey:      "id",
			OnPivotQuery: func(q contractsorm.PivotQuery) contractsorm.PivotQuery {
				return q.
					Where("scope", func(sub contractsorm.Query) contractsorm.Query {
						return sub.Table("ps_allowed_scopes").Select("scope").Where("primary_flag", 1)
					}).
					WhereIn("tier", func(sub contractsorm.Query) contractsorm.Query {
						return sub.Table("ps_allowed_tiers").Select("tier").Where("enabled", 1)
					})
			},
		},
		// AllBadges has no OnPivotQuery so tests can exercise call-time WherePivot / WherePivotIn subqueries.
		"AllBadges": contractsorm.Many2Many{
			Related:         &psBadge{},
			Table:           "ps_member_badges",
			ForeignPivotKey: "member_id",
			RelatedPivotKey: "badge_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

type psBadge struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
}

func (psBadge) TableName() string { return "ps_badges" }

type psPivotRow struct {
	MemberID uint64 `gorm:"column:member_id"`
	BadgeID  uint64 `gorm:"column:badge_id"`
	Scope    string `gorm:"column:scope"`
	Tier     string `gorm:"column:tier"`
	Note     string `gorm:"column:note"`
}

func (psPivotRow) TableName() string { return "ps_member_badges" }

func psSetupSQLite(t *testing.T) (contractsorm.Query, *psMember, *psMember, *psBadge, *psBadge, *psBadge) {
	t.Helper()

	base := newRelationQuery(t)
	runRelationSchema(t, base,
		`create table ps_members (id integer primary key autoincrement, name text not null)`,
		`create table ps_badges (id integer primary key autoincrement, name text not null)`,
		`create table ps_member_badges (member_id integer not null, badge_id integer not null, scope text not null default 'prod', tier text not null default 'gold', note text not null default '')`,
		`create table ps_allowed_scopes (scope text not null, primary_flag integer not null)`,
		`create table ps_allowed_tiers (tier text not null, enabled integer not null)`,
		`create table ps_allowed_pairs (pair_key text not null, enabled integer not null)`,
	)

	m1 := &psMember{Name: "m1"}
	m2 := &psMember{Name: "m2"}
	require.NoError(t, cloneRelationQuery(t, base).Create(m1))
	require.NoError(t, cloneRelationQuery(t, base).Create(m2))

	b1 := &psBadge{Name: "b1"}
	b2 := &psBadge{Name: "b2"}
	b3 := &psBadge{Name: "b3"}
	for _, b := range []*psBadge{b1, b2, b3} {
		require.NoError(t, cloneRelationQuery(t, base).Create(b))
	}

	// Lookup tables driving the subqueries:
	// primary allowed scope = "prod", enabled tiers = {"gold", "silver"}
	_, err := cloneRelationQuery(t, base).Exec(`insert into ps_allowed_scopes (scope, primary_flag) values ('prod', 1), ('dev', 0)`)
	require.NoError(t, err)
	_, err = cloneRelationQuery(t, base).Exec(`insert into ps_allowed_tiers (tier, enabled) values ('gold', 1), ('silver', 1), ('legacy', 0)`)
	require.NoError(t, err)
	_, err = cloneRelationQuery(t, base).Exec(`insert into ps_allowed_pairs (pair_key, enabled) values ('prod_gold', 1), ('dev_silver', 1), ('prod_legacy', 0)`)
	require.NoError(t, err)

	// Pivot rows:
	// m1 -> b1 (prod, gold)   MATCHES OnPivotQuery
	// m1 -> b2 (prod, legacy) excluded by tier WhereIn subquery
	// m1 -> b3 (dev,  gold)   excluded by scope Where subquery
	// m2 -> b2 (dev,  silver) excluded by scope Where subquery
	_, err = cloneRelationQuery(t, base).Exec(
		`insert into ps_member_badges (member_id, badge_id, scope, tier, note) values
		 (?, ?, 'prod', 'gold',   'init'),
		 (?, ?, 'prod', 'legacy', 'init'),
		 (?, ?, 'dev',  'gold',   'init'),
		 (?, ?, 'dev',  'silver', 'init')`,
		m1.ID, b1.ID,
		m1.ID, b2.ID,
		m1.ID, b3.ID,
		m2.ID, b2.ID,
	)
	require.NoError(t, err)

	return base, m1, m2, b1, b2, b3
}

func badgeNames(badges []*psBadge) []string {
	out := make([]string, len(badges))
	for i, b := range badges {
		out[i] = b.Name
	}
	return out
}

func TestOnPivotQuerySubquery_GetWithWhereHasSyncDetachUpdate_SQLite(t *testing.T) {
	base, m1, _, b1, b2, b3 := psSetupSQLite(t)

	t.Run("Related.Get applies OnPivotQuery subqueries (qualified)", func(t *testing.T) {
		var badges []*psBadge
		require.NoError(t, cloneRelationQuery(t, base).Related(m1, "Badges").OrderBy("ps_badges.id").Get(&badges))
		assert.Equal(t, []string{"b1"}, badgeNames(badges))
	})

	t.Run("With eager load applies OnPivotQuery subqueries", func(t *testing.T) {
		var members []psMember
		require.NoError(t, cloneRelationQuery(t, base).Model(&psMember{}).With("Badges").OrderBy("id").Get(&members))
		require.Len(t, members, 2)
		assert.Equal(t, []string{"b1"}, badgeNames(members[0].Badges))
		assert.Empty(t, members[1].Badges)
	})

	t.Run("WhereHas applies OnPivotQuery subqueries", func(t *testing.T) {
		var members []psMember
		require.NoError(t, cloneRelationQuery(t, base).Model(&psMember{}).WhereHas("Badges").OrderBy("id").Get(&members))
		require.Len(t, members, 1)
		assert.Equal(t, "m1", members[0].Name)
	})

	t.Run("UpdateExistingPivot uses bare replay and updates only matching scoped pivot rows", func(t *testing.T) {
		rel := cloneRelationQuery(t, base).Related(m1, "Badges").(contractsorm.BelongsToManyRelation)
		// Attempt to update b1 (matches scope) and b2 (does not match scope).
		affected1, err := rel.UpdateExistingPivot(b1.ID, map[string]any{"note": "updated"})
		require.NoError(t, err)
		assert.Equal(t, int64(1), affected1)

		affected2, err := cloneRelationQuery(t, base).Related(m1, "Badges").(contractsorm.BelongsToManyRelation).
			UpdateExistingPivot(b2.ID, map[string]any{"note": "should_not_change"})
		require.NoError(t, err)
		assert.Equal(t, int64(0), affected2)

		var rows []psPivotRow
		require.NoError(t, cloneRelationQuery(t, base).Model(&psPivotRow{}).Where("member_id", m1.ID).OrderBy("badge_id").Get(&rows))
		require.Len(t, rows, 3)
		assert.Equal(t, "updated", rows[0].Note)
		assert.Equal(t, "init", rows[1].Note)
		assert.Equal(t, "init", rows[2].Note)
	})

	t.Run("Sync uses bare replay for current-ids read and detaches only scoped rows", func(t *testing.T) {
		// Sync m1's Badges to [b2] with default attrs (prod, gold):
		// - Current scoped ids for m1 is [b1], so b1 is detached (prod, gold),
		// - b2 is attached as a new (prod, gold) row,
		// - Unscoped rows (m1->b2 prod/legacy and m1->b3 dev/gold) MUST remain untouched!
		rel := cloneRelationQuery(t, base).Related(m1, "Badges").(contractsorm.BelongsToManyRelation)
		res, err := rel.SyncWithPivot(map[any]map[string]any{
			b2.ID: {"scope": "prod", "tier": "gold", "note": "synced"},
		})
		require.NoError(t, err)
		assert.Equal(t, []any{b2.ID}, res.Attached)
		assert.Equal(t, []any{b1.ID}, res.Detached)

		var scopedBadges []*psBadge
		require.NoError(t, cloneRelationQuery(t, base).Related(m1, "Badges").OrderBy("ps_badges.id").Get(&scopedBadges))
		assert.Equal(t, []string{"b2"}, badgeNames(scopedBadges))

		var allPivotRows []psPivotRow
		require.NoError(t, cloneRelationQuery(t, base).Model(&psPivotRow{}).Where("member_id", m1.ID).OrderBy("badge_id").Get(&allPivotRows))
		// Remaining for m1: (b2, prod, legacy), (b2, prod, gold, synced), (b3, dev, gold)
		assert.Len(t, allPivotRows, 3)
		assert.Equal(t, b3.ID, allPivotRows[2].BadgeID)
	})

	t.Run("Detach uses bare replay and removes only rows matching OnPivotQuery subqueries", func(t *testing.T) {
		rel := cloneRelationQuery(t, base).Related(m1, "Badges").(contractsorm.BelongsToManyRelation)
		detached, err := rel.Detach()
		require.NoError(t, err)
		assert.Equal(t, int64(1), detached, "only the single prod/gold row (b2) should be detached")

		// Non-matching pivot rows for m1 (prod/legacy and dev/gold) must still exist!
		var remaining []psPivotRow
		require.NoError(t, cloneRelationQuery(t, base).Model(&psPivotRow{}).Where("member_id", m1.ID).OrderBy("badge_id").Get(&remaining))
		assert.Len(t, remaining, 2)
	})
}

func TestBelongsToMany_WherePivotAndWherePivotInSubquery_SQLite(t *testing.T) {
	base, m1, _, _, _, _ := psSetupSQLite(t)

	t.Run("WherePivot and OrWherePivot with subqueries", func(t *testing.T) {
		rel := cloneRelationQuery(t, base).Related(m1, "AllBadges").(contractsorm.BelongsToManyRelation)
		var badges []*psBadge
		err := rel.
			WherePivot("scope", func(sub contractsorm.Query) contractsorm.Query {
				return sub.Table("ps_allowed_scopes").Select("scope").Where("primary_flag", 1)
			}).
			WherePivotIn("tier", func(sub contractsorm.Query) contractsorm.Query {
				return sub.Table("ps_allowed_tiers").Select("tier").Where("enabled", 1)
			}).
			OrderBy("ps_badges.id").
			Get(&badges)
		require.NoError(t, err)
		assert.Equal(t, []string{"b1"}, badgeNames(badges))
	})

	t.Run("WherePivotNotIn with OrmBuilder subquery", func(t *testing.T) {
		disabledTiers := cloneRelationQuery(t, base).Table("ps_allowed_tiers").Select("tier").Where("enabled", 0)
		rel := cloneRelationQuery(t, base).Related(m1, "AllBadges").(contractsorm.BelongsToManyRelation)
		var badges []*psBadge
		err := rel.WherePivotNotIn("tier", disabledTiers).OrderBy("ps_badges.id").Get(&badges)
		require.NoError(t, err)
		assert.Equal(t, []string{"b1", "b3"}, badgeNames(badges))
	})

	t.Run("Expression column with WherePivotIn and WherePivotNotIn subqueries", func(t *testing.T) {
		expr := querybuilder.Raw("ps_member_badges.scope || '_' || ps_member_badges.tier")

		var matched []*psBadge
		err := cloneRelationQuery(t, base).Related(m1, "AllBadges").(contractsorm.BelongsToManyRelation).
			WherePivotIn(expr, func(sub contractsorm.Query) contractsorm.Query {
				return sub.Table("ps_allowed_pairs").Select("pair_key").Where("enabled", 1)
			}).
			OrderBy("ps_badges.id").
			Get(&matched)
		require.NoError(t, err)
		assert.Equal(t, []string{"b1"}, badgeNames(matched))

		var excluded []*psBadge
		err = cloneRelationQuery(t, base).Related(m1, "AllBadges").(contractsorm.BelongsToManyRelation).
			WherePivotNotIn(expr, cloneRelationQuery(t, base).Table("ps_allowed_pairs").Select("pair_key").Where("enabled", 1)).
			OrderBy("ps_badges.id").
			Get(&excluded)
		require.NoError(t, err)
		assert.Equal(t, []string{"b2", "b3"}, badgeNames(excluded))
	})
}
