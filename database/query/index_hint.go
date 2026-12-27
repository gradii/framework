package query

import (
	"github.com/gradii/framework/database/query/core"
)

// IndexHint mirrors Illuminate\Database\Query\IndexHint.
type IndexHint = core.IndexHint

// UseIndex suggests an index. Mirrors Builder::useIndex().
func (b *Builder) UseIndex(index string) *Builder {
	return b.setIndexHint("hint", index)
}

// ForceIndex forces an index. Mirrors Builder::forceIndex().
func (b *Builder) ForceIndex(index string) *Builder {
	return b.setIndexHint("force", index)
}

// IgnoreIndex ignores an index. Mirrors Builder::ignoreIndex().
func (b *Builder) IgnoreIndex(index string) *Builder {
	return b.setIndexHint("ignore", index)
}

func (b *Builder) setIndexHint(typ, index string) *Builder {
	b.State().IndexHint = &IndexHint{Type: typ, Index: index}
	return b
}
