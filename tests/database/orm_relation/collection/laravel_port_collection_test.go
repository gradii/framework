package collection

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/gradii/framework/support/collect"
)

// This file ports the applicable subset of Laravel's tests/Database/DatabaseEloquentCollectionTest.php
// (12.x) onto the framework's support/collect package: one Go test per portable Laravel test
// method, named TestCollection_<method without the test prefix>.
//
// The operations whose semantics support/collect reproduces are ported directly:
//
//   - Collection::add (the appending form) is support/collect's Push.
//   - max('foo') / min('foo') attribute reads are Max/Min with an accessor closure.
//   - contains($key, $operator, $value) is the where() predicate (Laravel's contains delegates to
//     operatorForWhere), so the port calls Where(field, operator, value) plus IsEmpty/IsNotEmpty;
//     attribute reads happen through exported struct fields instead of ArrayAccess offsets.
//   - contains(closure) is Filter(closure).IsNotEmpty().
//
// Eloquent-only collection operations (model-key dictionary methods like find/findOrFail/modelKeys/
// merge/diff/intersect/unique/only/except, hidden/visible/appends attribute mutation, collection
// load/loadExists/fresh/toQuery/multiply, and PHP queueable serialization) have no Go counterpart
// on support/collect and are intentionally omitted rather than skipped.

// collectionIDItem is the port's stand-in for the corpus's keyed models: an integer identity field
// where Laravel reads Model::getKey().
type collectionIDItem struct {
	ID int
}

// collectionFooItem is the corpus's plain attribute object, (object) ['foo' => 10].
type collectionFooItem struct {
	Foo int
}

// collectionNamedItem stands in for the ArrayAccess models that carry a name attribute; the Go
// collection reads the exported field instead of an offsetGet() offset.
type collectionNamedItem struct {
	Name string
}

func TestCollection_AddingItemsToCollection(t *testing.T) {
	// Laravel: (new Collection(['foo']))->add('bar')->add('baz') equals ['foo', 'bar', 'baz'].
	// add() is the collection's appending form; Go's Push is the same operation.
	c := collect.New("foo")
	c.Push("bar").Push("baz")

	assert.Equal(t, []string{"foo", "bar", "baz"}, c.All())
}

func TestCollection_GettingMaxItemsFromCollection(t *testing.T) {
	// Laravel: (new Collection([(object) ['foo' => 10], (object) ['foo' => 20]]))->max('foo') is 20.
	// Go's Max takes the attribute accessor as a closure.
	items := collect.New(collectionFooItem{Foo: 10}, collectionFooItem{Foo: 20})

	assert.Equal(t, 20.0, items.Max(func(item collectionFooItem) float64 { return float64(item.Foo) }))
}

func TestCollection_GettingMinItemsFromCollection(t *testing.T) {
	// Laravel: the same collection's min('foo') is 10.
	items := collect.New(collectionFooItem{Foo: 10}, collectionFooItem{Foo: 20})

	assert.Equal(t, 10.0, items.Min(func(item collectionFooItem) float64 { return float64(item.Foo) }))
}

func TestCollection_ContainsWithMultipleArguments(t *testing.T) {
	// Laravel: over [['id' => 1], ['id' => 2]] —
	//   contains('id', 1) is true, contains('id', '>=', 2) is true, contains('id', '>', 2) is false,
	//   doesntContain('id', 1) is false, doesntContain('id', '>=', 2) is false,
	//   doesntContain('id', '>', 2) is true.
	// contains(key, operator, value) delegates to the where() predicate, so the port calls
	// Where(field, operator, value) and asserts emptiness; the corpus's array rows become a struct
	// for the Go reflection field lookup.
	c := collect.New(collectionIDItem{ID: 1}, collectionIDItem{ID: 2})

	assert.True(t, c.Where("ID", 1).IsNotEmpty())
	assert.True(t, c.Where("ID", ">=", 2).IsNotEmpty())
	assert.False(t, c.Where("ID", ">", 2).IsNotEmpty())

	assert.False(t, c.Where("ID", 1).IsEmpty())
	assert.False(t, c.Where("ID", ">=", 2).IsEmpty())
	assert.True(t, c.Where("ID", ">", 2).IsEmpty())
}

func TestCollection_ContainsKeyAndValueIndicatesIfModelInArray(t *testing.T) {
	// Laravel: over models exposing name via ArrayAccess —
	//   contains('name', 'Taylor') is true, contains('name', 'Abigail') is true,
	//   contains('name', 'Dayle') is false, and the three doesntContain negations.
	// The ArrayAccess offsets become exported struct fields; contains(key, value) is the where()
	// predicate, so the port calls Where("Name", value) and asserts emptiness.
	c := collect.New(collectionNamedItem{Name: "Taylor"}, collectionNamedItem{Name: "Abigail"})

	assert.True(t, c.Where("Name", "Taylor").IsNotEmpty())
	assert.True(t, c.Where("Name", "Abigail").IsNotEmpty())
	assert.False(t, c.Where("Name", "Dayle").IsNotEmpty())

	assert.False(t, c.Where("Name", "Taylor").IsEmpty())
	assert.False(t, c.Where("Name", "Abigail").IsEmpty())
	assert.True(t, c.Where("Name", "Dayle").IsEmpty())
}

func TestCollection_ContainsClosureIndicatesIfModelInArray(t *testing.T) {
	// Laravel: over models keyed 1 and 2 —
	//   contains(fn ($model) => $model->getKey() < 2) is true,
	//   contains(fn ($model) => $model->getKey() > 2) is false, and the doesntContain negations.
	// contains(closure) is a filter: the Go port calls Filter(closure) and reads IsEmpty/IsNotEmpty;
	// the closure reads the model's ID field where Laravel calls getKey().
	c := collect.New(collectionIDItem{ID: 1}, collectionIDItem{ID: 2})

	assert.True(t, c.Filter(func(item collectionIDItem, _ int) bool { return item.ID < 2 }).IsNotEmpty())
	assert.False(t, c.Filter(func(item collectionIDItem, _ int) bool { return item.ID > 2 }).IsNotEmpty())

	assert.False(t, c.Filter(func(item collectionIDItem, _ int) bool { return item.ID < 2 }).IsEmpty())
	assert.True(t, c.Filter(func(item collectionIDItem, _ int) bool { return item.ID > 2 }).IsEmpty())
}

func TestCollection_Map(t *testing.T) {
	// Laravel: mapping over [one, two] with an identity closure returns the same items and the
	// result is still an Eloquent Collection.
	c := collect.New(collectionIDItem{ID: 1}, collectionIDItem{ID: 2})

	cAfterMap := c.Map(func(item collectionIDItem, _ int) any { return item })

	assert.Equal(t, []any{collectionIDItem{ID: 1}, collectionIDItem{ID: 2}}, cAfterMap.All())
	// The corpus's assertInstanceOf(Collection::class) is static in Go: Map always returns
	// *Collection[any], so the check documents the same guarantee.
	assert.IsType(t, &collect.Collection[any]{}, cAfterMap)
}
