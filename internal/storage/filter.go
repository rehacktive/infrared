package storage

import "slices"

// A zero Filter grants access to no components.
type Filter struct {
	Components  []string
	FullCatalog bool
}

func (g Filter) Allows(component string) bool {
	return g.FullCatalog || slices.Contains(g.Components, component)
}
