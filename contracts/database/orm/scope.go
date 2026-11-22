package orm

// The names the two framework-injected, soft-delete predicates answer to, so a caller can remove or
// replace exactly one of them by name via RemoveScope / ApplyScope — matching Laravel's
// withoutGlobalScope(SoftDeletingScope::class) for the model's own predicate and
// HasOneOrManyThrough::withTrashedParents() / withoutGlobalScope('SoftDeletableHasManyThrough') for
// a through relation's.

// SoftDeletingScope is the name a soft-deletable model's automatic "not deleted" predicate answers
// to. The value matches Laravel's SoftDeletingScope class name, so RemoveScope(SoftDeletingScope)
// drops this predicate while leaving other builder-mounted scopes applied, and
// RemoveScope(SoftDeletingScope) combined with OnlyTrashed keeps the "is not null" predicate
// OnlyTrashed adds.
const SoftDeletingScope = "Illuminate\\Database\\Eloquent\\SoftDeletingScope"

// SoftDeletableHasManyThrough is the name a HasOneThrough / HasManyThrough relation's through-side
// soft-delete predicate answers to. Removing that name — directly via
// RemoveScope(SoftDeletableHasManyThrough), or through the relation's WithTrashedParents() — drops
// the through predicate and leaves the related model's SoftDeletingScope in place.
const SoftDeletableHasManyThrough = "SoftDeletableHasManyThrough"
