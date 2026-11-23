package builder

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/errors"
)

type selfTreeNode struct {
	ID          uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID    *uint64 `gorm:"column:parent_id" db:"parent_id"`
	Name        string  `gorm:"column:name" db:"name"`
	ParentCount int64   `gorm:"column:parent_count;->" db:"parent_count"`
}

func (selfTreeNode) TableName() string { return "self_tree_nodes" }

func (selfTreeNode) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Parent": contractsorm.BelongsTo{
			Related:    &selfTreeNode{},
			ForeignKey: "parent_id",
			OwnerKey:   "id",
		},
		"Children": contractsorm.HasMany{
			Related:    &selfTreeNode{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
		},
		"Friends": contractsorm.Many2Many{
			Related:         &selfTreeNode{},
			Table:           "self_tree_friendships",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "friend_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

// TestSelfRelationSubqueryAliasAndErrorPropagation_SQLite verifies end-to-end against a real sqlite
// database that:
//  1. Self-referencing WhereHas / WithCount / WhereAttachedTo / WhereBelongsTo qualify columns with
//     the subquery alias (laravel_reserved_N), matching Laravel so node 2 (parent_id=1) matches
//     WhereKey(1) on its Parent instead of filtering the outer node.
//  2. Errors raised in WithCount / WhereHas callbacks or mounted scopes fail Get() immediately
//     instead of being swallowed.
func TestSelfRelationSubqueryAliasAndErrorPropagation_SQLite(t *testing.T) {
	base := newRelationQuery(t)
	runRelationSchema(t, base,
		`create table self_tree_nodes (id integer primary key autoincrement, parent_id integer, name text)`,
		`create table self_tree_friendships (user_id integer, friend_id integer)`,
	)

	root := &selfTreeNode{Name: "root"}
	require.NoError(t, cloneRelationQuery(t, base).Create(root))
	child := &selfTreeNode{ParentID: &root.ID, Name: "child"}
	require.NoError(t, cloneRelationQuery(t, base).Create(child))
	grandchild := &selfTreeNode{ParentID: &child.ID, Name: "grandchild"}
	require.NoError(t, cloneRelationQuery(t, base).Create(grandchild))

	_, err := cloneRelationQuery(t, base).Exec(
		`insert into self_tree_friendships (user_id, friend_id) values (?, ?)`, child.ID, root.ID,
	)
	require.NoError(t, err)

	idsOf := func(nodes []selfTreeNode) []uint64 {
		ids := make([]uint64, len(nodes))
		for i, n := range nodes {
			ids[i] = n.ID
		}
		return ids
	}

	t.Run("WhereHas Parent mounted scope WhereKey(1) returns node 2", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WhereHas("Parent", func(q contractsorm.Query) contractsorm.Query {
				return q.ApplyScope("only_root", func(s contractsorm.Query) contractsorm.Query {
					return s.WhereKey(root.ID)
				})
			}).
			OrderBy("id").
			Get(&rows)
		require.NoError(t, err)
		assert.Equal(t, []uint64{child.ID}, idsOf(rows))
	})

	t.Run("WhereHas Parent direct WhereKey(1) returns node 2", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WhereHas("Parent", func(q contractsorm.Query) contractsorm.Query {
				return q.WhereKey(root.ID)
			}).
			OrderBy("id").
			Get(&rows)
		require.NoError(t, err)
		assert.Equal(t, []uint64{child.ID}, idsOf(rows))
	})

	t.Run("WhereHas Parent mounted scope WithAttributes returns node 2", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WhereHas("Parent", func(q contractsorm.Query) contractsorm.Query {
				return q.ApplyScope("named_root", func(s contractsorm.Query) contractsorm.Query {
					return s.WithAttributes("name", "root")
				})
			}).
			OrderBy("id").
			Get(&rows)
		require.NoError(t, err)
		assert.Equal(t, []uint64{child.ID}, idsOf(rows))
	})

	t.Run("WhereHas Parent WhereBelongsTo(root) returns grandchild", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WhereHas("Parent", func(q contractsorm.Query) contractsorm.Query {
				return q.WhereBelongsTo(root, "Parent")
			}).
			OrderBy("id").
			Get(&rows)
		require.NoError(t, err)
		assert.Equal(t, []uint64{grandchild.ID}, idsOf(rows))
	})

	t.Run("WhereAttachedTo self Many2Many returns node 2", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WhereAttachedTo(root, "Friends").
			OrderBy("id").
			Get(&rows)
		require.NoError(t, err)
		assert.Equal(t, []uint64{child.ID}, idsOf(rows))
	})

	t.Run("nested self WhereHas Parent->Parent WhereKey(1) returns grandchild", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WhereHas("Parent", func(q contractsorm.Query) contractsorm.Query {
				return q.WhereHas("Parent", func(gp contractsorm.Query) contractsorm.Query {
					return gp.WhereKey(root.ID)
				})
			}).
			OrderBy("id").
			Get(&rows)
		require.NoError(t, err)
		assert.Equal(t, []uint64{grandchild.ID}, idsOf(rows))
	})

	t.Run("WithCount Parent mounted scope WhereKey(1) counts 1 only for node 2", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WithCount(contractsorm.RelationCount{
				Name: "Parent",
				Callback: func(q contractsorm.Query) contractsorm.Query {
					return q.ApplyScope("only_root", func(s contractsorm.Query) contractsorm.Query {
						return s.WhereKey(root.ID)
					})
				},
			}).
			OrderBy("id").
			Get(&rows)
		require.NoError(t, err)
		require.Len(t, rows, 3)
		assert.Equal(t, int64(0), rows[0].ParentCount)
		assert.Equal(t, int64(1), rows[1].ParentCount)
		assert.Equal(t, int64(0), rows[2].ParentCount)
	})

	t.Run("WithCount mounted scope OrderBy invalid fails Get", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WithCount(contractsorm.RelationCount{
				Name: "Children",
				Callback: func(q contractsorm.Query) contractsorm.Query {
					return q.ApplyScope("bad", func(s contractsorm.Query) contractsorm.Query {
						return s.OrderBy("id", "invalid")
					})
				},
			}).
			Get(&rows)
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)
	})

	t.Run("WithCount direct callback OrderBy invalid fails Get", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WithCount(contractsorm.RelationCount{
				Name: "Children",
				Callback: func(q contractsorm.Query) contractsorm.Query {
					return q.OrderBy("id", "invalid")
				},
			}).
			Get(&rows)
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)
	})

	t.Run("WhereHas mounted scope OrderBy invalid fails Get", func(t *testing.T) {
		var rows []selfTreeNode
		err := cloneRelationQuery(t, base).Model(&selfTreeNode{}).
			WhereHas("Children", func(q contractsorm.Query) contractsorm.Query {
				return q.ApplyScope("bad", func(s contractsorm.Query) contractsorm.Query {
					return s.OrderBy("id", "invalid")
				})
			}).
			Get(&rows)
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)
	})
}
