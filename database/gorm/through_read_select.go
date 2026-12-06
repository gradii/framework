package gorm

import querybuilder "github.com/gradii/framework/database/query"

// applyThroughReadSelect rewrites a through relation read's select list the way
// HasOneOrManyThrough::prepareQueryBuilder and HasOneOrManyThrough::shouldSelect do for model-row
// reads (get/first/find/findMany/sole/cursor/chunk/chunkById/lazy/paginate/simplePaginate and eager
// loads): the related table's own columns — `<related>.*`, or the columns already chosen — plus the
// through's parent key aliased as `laravel_through_key`. Both plain and one-of-many through
// model-row reads receive `"<through>"."<firstKey>" as "laravel_through_key"`; non-empty select
// lists (such as `"<related>".*` installed by applyOneOfManyToReadPath or an explicit Select) are
// preserved without duplicating `"<related>".*`. The oracle (illuminate/database v12.55.1, executed
// against sqlite with a country->posts-through-users schema) measures `$country->posts()->get()` as
//
//	select "posts".*, "users"."country_id" as "laravel_through_key"
//	from "posts" inner join "users" on "users"."id" = "posts"."user_id"
//	where "users"."country_id" = ?
//
// and `first(['title', 'body'])` as `select "title", "body", "users"."country_id" as
// "laravel_through_key" ... limit 1`. The alias is what keeps the joined through row's same-named
// columns (id, email, timestamps) from overwriting the related row's when the row hydrates.
//
// Non-model reads that Laravel forwards to the Eloquent builder rather than the relation — pluck,
// value, valueOrFail, and exists — suppress this rewrite (through withoutThroughReadSelect or
// compileModeRawSelect), because there the builder writes or preserves its own select list without
// the alias.
func (r *OrmBuilder) applyThroughReadSelect(builder *querybuilder.Builder) {
	cfg := r.throughRead()
	if cfg == nil || cfg.suppressSelect {
		return
	}

	if len(builder.Selects()) == 0 {
		builder.SelectRaw(r.ident(cfg.relatedTable, "*"), nil)
	}

	builder.SelectRaw(r.ident(cfg.throughTable, cfg.firstKey)+" as "+r.ident("laravel_through_key"), nil)
}

// withoutThroughReadSelect returns a handle with the through-read select rewrite skipped for one
// statement without deep-cloning r.query, while preserving through-model soft-delete metadata.
func (r *OrmBuilder) withoutThroughReadSelect() *OrmBuilder {
	cfg := r.throughRead()
	if cfg == nil || cfg.suppressSelect {
		return r
	}
	if r.owned {
		cfgCopy := *cfg
		cfgCopy.suppressSelect = true
		r.relation.through = &cfgCopy

		return r
	}

	shallow := *r
	shallow.owned = false
	relCopy := *r.relation
	cfgCopy := *cfg
	cfgCopy.suppressSelect = true
	relCopy.through = &cfgCopy
	shallow.relation = &relCopy

	return &shallow
}
