package relations

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/errors"
)

type selectRecorderBuilder struct {
	Builder
	events []string
}

func (s *selectRecorderBuilder) Select(columns ...string) contractsorm.EngineQuery {
	s.events = append(s.events, "select:"+joinStrings(columns))
	return s
}

func (s *selectRecorderBuilder) Where(query any, args ...any) contractsorm.EngineQuery {
	s.events = append(s.events, "where")
	return s
}

func joinStrings(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}

func TestParseEagerLoad(t *testing.T) {
	cb := contractsorm.RelationCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q })

	type expected struct {
		relation    string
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
			name: "column pruning creates select constraint callback",
			args: []any{"Books:id,name"},
			want: []expected{{relation: "Books", callbackSet: true}},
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
			args: []any{map[string]func(contractsorm.EngineQuery) contractsorm.EngineQuery{"Roles": func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q }}},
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
			name: "nested dot with select columns on leaf",
			args: []any{"Books.Author:id,name"},
			want: []expected{
				{relation: "Books"},
				{relation: "Books.Author", callbackSet: true},
			},
		},
		{
			name: "nested map syntax [attribute => array]",
			args: []any{map[string][]string{"Books:id,user_id": {"Author:id,name"}}},
			want: []expected{
				{relation: "Books", callbackSet: true},
				{relation: "Books.Author", callbackSet: true},
			},
		},
		{
			name: "duplicate combines constraint",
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
			require.NoError(t, err)
			require.Len(t, got, len(tc.want), "entry count")
			for i := 0; i < len(tc.want) && i < len(got); i++ {
				assert.Equal(t, tc.want[i].relation, got[i].Relation, "relation[%d]", i)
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

	t.Run("empty relation before colon", func(t *testing.T) {
		_, err := ParseEagerLoad([]any{":id,name"})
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

func TestCreateSelectWithConstraint(t *testing.T) {
	t.Run("non-BelongsToMany selects exact columns verbatim", func(t *testing.T) {
		entries, err := ParseEagerLoad([]any{"Books:bar,baz"})
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.NotNil(t, entries[0].Callback)

		rec := &selectRecorderBuilder{}
		rel := Wrap(rec, nil, "Books", RelationInfo{Kind: KindHasMany, RelatedTable: "books"}, Hooks{})
		got := entries[0].Callback(rel)
		assert.Equal(t, []string{"select:bar,baz"}, rec.events)
		_, stillHasMany := got.(contractsorm.HasManyRelation)
		assert.True(t, stillHasMany, "wrapped relation stays wrapped after select constraint")
	})

	t.Run("BelongsToMany and MorphToMany qualify unqualified columns with related table", func(t *testing.T) {
		entries, err := ParseEagerLoad([]any{"Roles:id,roles.name,meta->a.b"})
		require.NoError(t, err)
		require.Len(t, entries, 1)

		for _, kind := range []Kind{KindMany2Many, KindMorphToMany} {
			rec := &selectRecorderBuilder{}
			rel := Wrap(rec, nil, "Roles", RelationInfo{Kind: kind, RelatedTable: "roles"}, Hooks{})
			got := entries[0].Callback(rel)
			assert.Equal(t, []string{"select:roles.id,roles.name,meta->a.b"}, rec.events)
			_, stillBtm := got.(contractsorm.BelongsToManyRelation)
			assert.True(t, stillBtm)
		}
	})

	t.Run("combineConstraints preserves BelongsToMany wrapper across callback returning inner Builder", func(t *testing.T) {
		entries, err := ParseEagerLoad([]any{
			"Roles:id,name",
			map[string]contractsorm.RelationCallback{
				"Roles": func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.Where("active", 1)
				},
			},
		})
		require.NoError(t, err)
		require.Len(t, entries, 1)

		rec := &selectRecorderBuilder{}
		rel := Wrap(rec, nil, "Roles", RelationInfo{Kind: KindMany2Many, RelatedTable: "roles"}, Hooks{})
		entries[0].Callback(rel)
		assert.Equal(t, []string{"where", "select:roles.id,roles.name"}, rec.events)
	})
}

func TestDirectNestedEntries(t *testing.T) {
	list, err := ParseEagerLoad([]any{"Books", "Books.Author", "Books.Reviews", "Roles"})
	assert.NoError(t, err)

	got := DirectNestedEntries(list, "Books")
	assert.Len(t, got, 2)
	assert.Equal(t, "Author", got[0].Relation)
	assert.Equal(t, "Reviews", got[1].Relation)
}

func TestCombineConstraintsOrder(t *testing.T) {
	t.Run("['Posts' => cb, 'Posts:id,user_id'] runs later select first then earlier cb", func(t *testing.T) {
		rec := &selectRecorderBuilder{}
		cb := contractsorm.RelationCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			rec.events = append(rec.events, "cb")
			return q
		})
		entries, err := ParseEagerLoad([]any{
			map[string]contractsorm.RelationCallback{"Posts": cb},
			"Posts:id,user_id",
		})
		require.NoError(t, err)
		require.Len(t, entries, 1)

		entries[0].Callback(rec)
		assert.Equal(t, []string{"select:id,user_id", "cb"}, rec.events)
	})

	t.Run("['Posts:id,user_id', 'Posts' => cb] runs later cb first then earlier select", func(t *testing.T) {
		rec := &selectRecorderBuilder{}
		cb := contractsorm.RelationCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			rec.events = append(rec.events, "cb")
			return q
		})
		entries, err := ParseEagerLoad([]any{
			"Posts:id,user_id",
			map[string]contractsorm.RelationCallback{"Posts": cb},
		})
		require.NoError(t, err)
		require.Len(t, entries, 1)

		entries[0].Callback(rec)
		assert.Equal(t, []string{"cb", "select:id,user_id"}, rec.events)
	})
}
