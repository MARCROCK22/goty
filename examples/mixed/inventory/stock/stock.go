// Package stock has files in Go and in goty, which see each other as any files of a
// package do.
package stock

import "slices"

// An Item is something in the stock.
type Item struct {
	Name  string
	Units int
}

// A Stock is a list of items.
type Stock struct{ items []Item }

// New returns a stock with items.
func New(items ...Item) *Stock { return &Stock{items} }

// Missing returns the names of the items that somebody has to buy. The variants of an
// enum are constants here: LevelOut is Level.Out.
func (s *Stock) Missing() []string {
	var names []string
	for _, i := range s.items {
		if slices.Contains([]Level{LevelOut, LevelLow}, i.Level()) {
			names = append(names, i.Name)
		}
	}
	return names
}
