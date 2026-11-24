package relations

import (
	"testing"

	"github.com/stretchr/testify/assert"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/errors"
)

func TestParseEagerLoad(t *testing.T) {
	cb := contractsorm.RelationCallback(func(q contractsorm.Query) contractsorm.Query { return q })

	type expected struct {
		relation    string
		columns     []string
		callbackSet bool
	}

	cases := []struct {
		name string
		args []any
		want []expected
	}{
		{
			name: "single string",
			args: []any{"Books"},
			want: []expected{{relation: "Books"}},
		},
		{
			name: "string + callback",
			args: []any{"Books", cb},
			want: []expected{{relation: "Books", callbackSet: true}},
		},
		{
			name: "multiple strings",
			args: []any{"Books", "Roles", "Address"},
			want: []expected{
				{relation: "Books"},
				{relation: "Roles"},
				{relation: "Address"},
			},
		},
		{
			name: "column pruning",
			args: []any{"Books:id,name"},
			want: []expected{{relation: "Books", columns: []string{"id", "name"}}},
		},
		{
			name: "column pruning with whitespace",
			args: []any{"Books: id , name "},
			want: []expected{{relation: "Books", columns: []string{"id", "name"}}},
		},
		{
			name: "map with callback",
			args: []any{map[string]contractsorm.RelationCallback{"Books": cb}},
			want: []expected{{relation: "Books", callbackSet: true}},
		},
		{
			name: "map with nil callback",
			args: []any{map[string]contractsorm.RelationCallback{"Roles": nil}},
			want: []expected{{relation: "Roles"}},
		},
		{
			name: "func map literal",
			args: []any{map[string]func(contractsorm.Query) contractsorm.Query{"Roles": func(q contractsorm.Query) contractsorm.Query { return q }}},
			want: []expected{{relation: "Roles", callbackSet: true}},
		},
		{
			name: "[]string",
			args: []any{[]string{"Books", "Roles"}},
			want: []expected{
				{relation: "Books"},
				{relation: "Roles"},
			},
		},
		{
			name: "[]any mix",
			args: []any{[]any{"Books", map[string]contractsorm.RelationCallback{"Roles": cb}}},
			want: []expected{
				{relation: "Books"},
				{relation: "Roles", callbackSet: true},
			},
		},
		{
			name: "nested dot",
			args: []any{"Books.Author"},
			want: []expected{
				{relation: "Books"},
				{relation: "Books.Author"},
			},
		},
		{
			name: "nested dot with callback on leaf",
			args: []any{"Books.Author", cb},
			want: []expected{
				{relation: "Books"},
				{relation: "Books.Author", callbackSet: true},
			},
		},
		{
			name: "duplicate later wins",
			args: []any{"Books", map[string]contractsorm.RelationCallback{"Books": cb}},
			want: []expected{{relation: "Books", callbackSet: true}},
		},
		{
			name: "synthetic prefix does not clobber leaf already set",
			args: []any{"Books", "Books.Author"},
			want: []expected{
				{relation: "Books"},
				{relation: "Books.Author"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseEagerLoad(tc.args)
			assert.NoError(t, err)
			assert.Len(t, got, len(tc.want), "entry count")
			for i := 0; i < len(tc.want) && i < len(got); i++ {
				assert.Equal(t, tc.want[i].relation, got[i].Relation, "relation[%d]", i)
				assert.Equal(t, tc.want[i].columns, got[i].Columns, "columns[%d]", i)
				assert.Equal(t, tc.want[i].callbackSet, got[i].Callback != nil, "callback set[%d]", i)
			}
		})
	}
}

func TestParseEagerLoadErrors(t *testing.T) {
	t.Run("unsupported type", func(t *testing.T) {
		_, err := ParseEagerLoad([]any{123})
		assert.True(t, errors.Is(err, errors.OrmEagerLoadInvalidArgument))
	})

	t.Run("empty string", func(t *testing.T) {
		_, err := ParseEagerLoad([]any{""})
		assert.True(t, errors.Is(err, errors.OrmEagerLoadEmptyRelation))
	})

	t.Run("dot path with empty segment", func(t *testing.T) {
		_, err := ParseEagerLoad([]any{"Books..Author"})
		assert.True(t, errors.Is(err, errors.OrmEagerLoadEmptyRelation))
	})

	t.Run("nil values are skipped", func(t *testing.T) {
		got, err := ParseEagerLoad([]any{nil, "Books", nil})
		assert.NoError(t, err)
		assert.Len(t, got, 1)
		assert.Equal(t, "Books", got[0].Relation)
	})
}

func TestSplitRelationSelect(t *testing.T) {
	cases := []struct {
		raw     string
		name    string
		columns []string
	}{
		{"Books", "Books", nil},
		{"Books:id", "Books", []string{"id"}},
		{"Books:id,name", "Books", []string{"id", "name"}},
		{"Books: id , name ", "Books", []string{"id", "name"}},
		{"Books:", "Books", nil},
		{"Books:,,", "Books", nil},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			name, cols := splitRelationSelect(tc.raw)
			assert.Equal(t, tc.name, name)
			assert.Equal(t, tc.columns, cols)
		})
	}
}

func TestDirectNestedEntries(t *testing.T) {
	list, err := ParseEagerLoad([]any{"Books", "Books.Author", "Books.Reviews", "Roles"})
	assert.NoError(t, err)

	got := DirectNestedEntries(list, "Books")
	assert.Len(t, got, 2)
	assert.Equal(t, "Author", got[0].Relation)
	assert.Equal(t, "Reviews", got[1].Relation)
}

func TestEagerLoadEntry_RunStepsOrder(t *testing.T) {
	t.Run("two-arg With('Posts:id,user_id', cb) runs select before callback", func(t *testing.T) {
		var order []string
		cb := contractsorm.RelationCallback(func(q contractsorm.Query) contractsorm.Query {
			order = append(order, "cb")
			return q
		})
		entries, err := ParseEagerLoad([]any{"Posts:id,user_id", cb})
		assert.NoError(t, err)
		assert.Len(t, entries, 1)

		entries[0].RunSteps(
			func(cols []string) { order = append(order, "select:"+cols[0]+","+cols[1]) },
			func(fn contractsorm.RelationCallback) { fn(nil) },
		)
		assert.Equal(t, []string{"select:id,user_id", "cb"}, order)
	})

	t.Run("['Posts' => cb, 'Posts:id,user_id'] runs later select first then earlier cb", func(t *testing.T) {
		var order []string
		cb := contractsorm.RelationCallback(func(q contractsorm.Query) contractsorm.Query {
			order = append(order, "cb")
			return q
		})
		entries, err := ParseEagerLoad([]any{
			map[string]contractsorm.RelationCallback{"Posts": cb},
			"Posts:id,user_id",
		})
		assert.NoError(t, err)
		assert.Len(t, entries, 1)

		entries[0].RunSteps(
			func(cols []string) { order = append(order, "select:"+cols[0]+","+cols[1]) },
			func(fn contractsorm.RelationCallback) { fn(nil) },
		)
		assert.Equal(t, []string{"select:id,user_id", "cb"}, order)
	})

	t.Run("['Posts:id,user_id', 'Posts' => cb] runs later cb first then earlier select", func(t *testing.T) {
		var order []string
		cb := contractsorm.RelationCallback(func(q contractsorm.Query) contractsorm.Query {
			order = append(order, "cb")
			return q
		})
		entries, err := ParseEagerLoad([]any{
			"Posts:id,user_id",
			map[string]contractsorm.RelationCallback{"Posts": cb},
		})
		assert.NoError(t, err)
		assert.Len(t, entries, 1)

		entries[0].RunSteps(
			func(cols []string) { order = append(order, "select:"+cols[0]+","+cols[1]) },
			func(fn contractsorm.RelationCallback) { fn(nil) },
		)
		assert.Equal(t, []string{"cb", "select:id,user_id"}, order)
	})
}
